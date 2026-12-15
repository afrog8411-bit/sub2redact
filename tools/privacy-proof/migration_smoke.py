"""Exercise real Linux binaries, disposable PostgreSQL and Redis. Synthetic loopback only."""
import argparse
import contextlib
from concurrent.futures import ThreadPoolExecutor
from decimal import Decimal
import http.client
import http.server
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import subprocess as sp
import tempfile
import threading
import time

from migration_audit import psql_session
from stack_smoke import DOCKER
from handoff import control, digest, public, require, switch, Failure
from stack_smoke import BACKEND, ROOT, Echo, HOST, EMAIL, MODEL, docker, wait_postgres, request


def port():
    with socket.socket() as sock:
        sock.bind((HOST,0))
        return sock.getsockname()[1]


def until(test, msg, timeout=30):
    end=time.monotonic()+timeout
    while time.monotonic()<end:
        try:
            if test():
                return
        except OSError:
            pass
        time.sleep(.1)
    raise Failure(msg)


class Service:
    def __init__(self,root,link,env,log):
        self.root,self.link,self.env,self.log=root,link,env,log
        self.proc=None

    def stopped(self):
        return self.proc is None or self.proc.poll() is not None

    def confirm(self,expected):
        require(not self.stopped() and Path('/proc',str(self.proc.pid),'exe').samefile(expected),
                'wrong active program')

    def start(self):
        require(self.stopped(),'concurrent writers')
        self.proc=sp.Popen([self.link],cwd=self.root,env=self.env,stdout=self.log,stderr=sp.STDOUT)

    def stop(self):
        if not self.stopped():
            self.proc.terminate()
            require(self.proc.wait(timeout=40)==0,'unclean stop')

    def cleanup(self):
        if not self.stopped():
            self.proc.terminate()
            try:
                self.proc.wait(timeout=30)
            except sp.TimeoutExpired:
                self.proc.kill()
                self.proc.wait()


class Provider(Echo):
    def do_POST(self):
        if not self.server.hold or self.path!='/v1/chat/completions':
            return super().do_POST()
        raw=self.rfile.read(int(self.headers['Content-Length']))
        self.server.calls.append((self.path,raw,str(self.headers)))
        text=json.loads(raw)['messages'][-1]['content']
        self.send_response(200)
        self.send_header('Content-Type','text/event-stream')
        self.end_headers()
        def emit(content,stop):
            event=dict(id='chatcmpl-stream',object='chat.completion.chunk',model=MODEL,created=1710000000,
                       choices=[dict(index=0,delta=dict(content=content),finish_reason=stop)])
            if stop:
                event['usage']=dict(prompt_tokens=17,completion_tokens=5,total_tokens=22)
            self.wfile.write(('data: '+json.dumps(event)+'\n\n').encode())
            self.wfile.flush()
        emit('start ',None)
        self.server.release.wait(25)
        emit(text,'stop')
        self.wfile.write(b'data: [DONE]\n\n')


def seed(sql, upstream, key, ws_key, password):
    creds=json.dumps(dict(api_key='synthetic',base_url=upstream))
    sql(f"""BEGIN;
    CREATE EXTENSION IF NOT EXISTS pgcrypto;
    INSERT INTO users(email,password_hash,balance) VALUES ('fixture@example.invalid',crypt('{password}',gen_salt('bf',10)),10);
    INSERT INTO groups(name,platform) VALUES ('chat','openai'),('socket','openai'),('plan','openai');
    INSERT INTO accounts(name,platform,type,credentials,extra) VALUES
        ('chat','openai','apikey','{creds}','{{"openai_responses_mode":"force_chat_completions"}}'),
        ('socket','openai','apikey','{creds}','{{"openai_responses_mode":"force_responses"}}');
    INSERT INTO account_groups(account_id,group_id) SELECT a.id,g.id FROM accounts a JOIN groups g ON a.name=g.name;
    INSERT INTO api_keys(user_id,key,name,group_id) SELECT u.id,
        CASE WHEN g.name='chat' THEN '{key}' ELSE '{ws_key}' END,g.name,g.id
        FROM users u,groups g WHERE u.email='fixture@example.invalid' AND g.name IN ('chat','socket');
    INSERT INTO user_allowed_groups(user_id,group_id) SELECT u.id,g.id FROM users u,groups g WHERE u.email='fixture@example.invalid' AND g.name='plan';
    INSERT INTO user_group_rate_multipliers(user_id,group_id,rate_multiplier)
        SELECT u.id,g.id,1.25 FROM users u,groups g WHERE u.email='fixture@example.invalid' AND g.name='chat';
    INSERT INTO subscription_plans(group_id,name,price) SELECT id,'fixture',19 FROM groups WHERE name='plan';
    INSERT INTO user_subscriptions(user_id,group_id,starts_at,expires_at)
        SELECT u.id,g.id,now(),now()+interval '10 days' FROM users u,groups g WHERE u.email='fixture@example.invalid' AND g.name='plan';
    COMMIT;""")


def panel(front, path, body=None, token=None):
    with contextlib.closing(http.client.HTTPConnection(HOST,front,timeout=12)) as client:
        headers={'Content-Type':'application/json'}
        if token:
            headers['Authorization']='Bearer '+token
        client.request('POST' if body else 'GET','/api/v1/'+path,json.dumps(body) if body else None,headers)
        r=client.getresponse()
        require(r.status==200,'local session rejected')
        return json.loads(r.read())['data']


def exercise(root, stack, sql, redis_port, dbport, pw, programs, gate):
    from websockets.sync.client import connect
    from websockets.exceptions import ConnectionClosed
    provider=stack.enter_context(http.server.ThreadingHTTPServer((HOST,0),Provider))
    provider.calls=[]
    provider.hold=False
    provider.release=threading.Event()
    threading.Thread(target=provider.serve_forever,daemon=True).start()
    stack.callback(provider.shutdown)
    upstream=f'http://{HOST}:{provider.server_port}'
    front,back=port(),port()
    require(front!=back,'retry with distinct ports')
    config=dict(server=dict(host=HOST,port=back),database=dict(host=HOST,port=dbport,user='postgres',dbname='postgres',
                password=pw,sslmode='disable'),redis=dict(host=HOST,port=redis_port),jwt=dict(secret=secrets.token_hex(32)),
                totp=dict(encryption_key=secrets.token_hex(32)),update=dict(proxy_url=upstream),
                pricing=dict(remote_url=upstream+'/prices',hash_url=upstream+'/hash',
                fallback_file=str(BACKEND/'resources/model-pricing/model_prices_and_context_window.json')))
    (root/'config.yaml').write_text(json.dumps(config))
    env=dict(DATA_DIR=str(root),HOME=str(root),TMPDIR=str(root),NO_PROXY=HOST,HTTP_PROXY=upstream,HTTPS_PROXY=upstream,
             GOMAXPROCS='3',GOMEMLIMIT='1300MiB',SUB2REDACT_DRAIN_SECONDS='25')
    link=root/'current'
    link.symlink_to(programs['upstream'])
    log=stack.enter_context((root/'app.log').open('wb'))
    app=Service(root,link,env,log)
    stack.callback(app.cleanup)
    ctl=root/'ctl'
    proxy=stack.enter_context(sp.Popen([gate,'--listen',str(front),'--target',str(back),'--control',ctl,
                        '--max-wait','45'],env=env,cwd=root,stdout=log,stderr=sp.STDOUT))
    stack.callback(proxy.terminate)
    app.start()
    until(lambda: not app.stopped() and public(back,'/health')=={'status':'ok'},'upstream startup',60)
    app.stop()
    key,ws_key,password='sk-'+secrets.token_hex(24),'sk-'+secrets.token_hex(24),secrets.token_hex(20)
    seed(sql,upstream,key,ws_key,password)
    app.start()
    until(lambda: public(back,'/health')=={'status':'ok'},'seeded upstream')
    control(ctl,'resume')
    print('upstream ready',flush=True)
    login=dict(email='fixture@example.invalid',password=password)
    jwt=panel(front,'auth/login',login)['access_token']
    user=panel(front,'auth/me',token=jwt)['id']
    path='/v1/chat/completions'
    def chat(text):
        payload=dict(model=MODEL,messages=[dict(role='user',content=text)])
        with contextlib.closing(http.client.HTTPConnection(HOST,front,timeout=48)) as conn:
            conn.request('POST',path,json.dumps(payload),{'Authorization':'Bearer '+key,'Content-Type':'application/json'})
            res=conn.getresponse()
            require(res.status==200,'queued request HTTP '+str(res.status))
            require(json.loads(res.read())['choices'][0]['message']['content']==text,'chat roundtrip')
    def ledger(expected):
        until(lambda:int(sql("SELECT count(*) FROM usage_logs"))==expected,'usage row count',10)
        balance,cost,unique=sql("SELECT (SELECT balance FROM users WHERE email='fixture@example.invalid'),sum(actual_cost),count(distinct request_id) FROM usage_logs").split('|')
        require(Decimal(cost)>0 and Decimal(balance)+Decimal(cost)==10 and int(unique)==expected,'billing mismatch')
        require(len(provider.calls)==expected,'upstream count mismatch')
    chat('ordinary baseline')
    ledger(1)
    records=[]
    def change(target, **kw):
        program=programs[target]
        result=switch(link,program,digest(program),ctl,app,sql,**kw)
        records.append(result)
        print('verified transition',target,result['before'],result['after'],result['pause_ms'],flush=True)
        require(panel(front,'auth/me',token=jwt)['id']==user,'session continuity')
        require(panel(front,'auth/login',login)['access_token'],'re-login')
    with ThreadPoolExecutor(max_workers=4) as pool:
        provider.hold=True
        with contextlib.closing(http.client.HTTPConnection(HOST,front,timeout=30)) as conn:
            body=dict(model=MODEL,messages=[dict(role='user',content='streamed')],stream=True)
            conn.request('POST',path,json.dumps(body),{'Authorization':'Bearer '+key,'Content-Type':'application/json'})
            stream=conn.getresponse()
            require(stream.status==200 and b'start ' in stream.readline(),'SSE not streaming')
            provider.hold=False
            queued=[]
            def during_pause():
                require(control(ctl)['active']>=1,'stream not counted')
                queued.extend([pool.submit(chat,'held '+str(i)+' '+EMAIL) for i in range(2)])
                until(lambda:control(ctl)['pending']==2,'pending count')
                require(len(provider.calls)==2,'request forwarded before cutover')
                provider.release.set()
                remain=stream.read()
                require(b'streamed' in remain and b'[DONE]' in remain,'SSE interrupted')
                ledger(2)
            try:
                change('candidate',first=True,on_paused=during_pause)
            finally:
                provider.release.set()
            for future in queued:
                future.result()
    ledger(4)
    require(all(EMAIL not in json.dumps(json.loads(data))+headers and b'{{EMAIL_' in data
                for _,data,headers in provider.calls[2:]),'masked traffic check')
    request(front,path,key,'API_KEY=sk-'+'Sample12'*5,403)
    ledger(4)
    with connect(f'ws://{HOST}:{front}/v1/responses',proxy=None,compression=None,close_timeout=4,
                 additional_headers={'Authorization':'Bearer '+ws_key}) as sock:
        sock.send(json.dumps(dict(type='response.create',model='gpt-5.4',input=EMAIL)))
        while True:
            event=json.loads(sock.recv(timeout=10))
            require(event['type']!='error','WS generation failed')
            if event['type']=='response.completed':
                require(event['response']['output'][0]['content'][0]['text']==EMAIL,'WS restore')
                break
        ledger(5)
        with ThreadPoolExecutor(max_workers=1) as pool:
            pending=pool.submit(change,'previous',active_ws=True)
            try:
                sock.recv(timeout=20)
                raise Failure('missing WS shutdown')
            except ConnectionClosed as exc:
                require(exc.rcvd and exc.rcvd.code==1012,'WS restart code')
            pending.result()
    chat('rollback '+EMAIL)
    ledger(6)
    change('candidate')
    chat('restored '+EMAIL)
    ledger(7)
    require(all(EMAIL not in json.dumps(json.loads(raw))+headers for _,raw,headers in provider.calls[2:]),'plaintext forwarded')
    app.stop()
    log.flush()
    require(EMAIL.encode() not in (root/'app.log').read_bytes(),'log marker')
    return dict(schema='sub2redact-handoff-v1',environment='isolated_synthetic',transitions=records,
                queued=2,sse_completed=True,ws_close=1012,login_preserved=True,usage_rows=7,
                balance_reconciled=True,credential_forwarded=0,masked=True)


def run(args, scenario=exercise):
    programs={}
    with tempfile.TemporaryDirectory(prefix='handoff-') as folder,contextlib.ExitStack() as stack:
        root=Path(folder)
        for name in ['upstream','candidate','previous','gate']:
            path=root/name
            shutil.copyfile(getattr(args,name),path)
            path.chmod(0o700)
            programs[name]=path
        label='sub2redact.handoff='+secrets.token_hex(16)
        def clean():
            for cid in docker('ps','-aq','--no-trunc','--filter','label='+label).splitlines():
                require(re.fullmatch('[0-9a-f]{64}',cid),'bad fixture id')
                docker('rm','-fv',cid)
        stack.callback(clean)
        pw=secrets.token_hex(24)
        cid=docker('create','--pull=never','--label',label,'--tmpfs','/var/lib/postgresql/data:rw,size=256m',
                   '-p','127.0.0.1::5432','-e','POSTGRES_PASSWORD='+pw,'pgvector/pgvector:pg16')
        require(re.fullmatch('[0-9a-f]{64}',cid),'bad cluster')
        docker('start',cid)
        wait_postgres(cid)
        dbhost,dbport=docker('port',cid,'5432/tcp').split(':')
        require(dbhost==HOST,'not local')
        sql=stack.enter_context(psql_session([DOCKER,'exec','-i',cid],['-U','postgres']))
        def execute(query):
            return sql(query.rstrip().rstrip(';')+';')
        redis=stack.enter_context(sp.Popen(['python3','-I','-B','tools/privacy-proof/stack_real_redis.py',
            os.environ['PRIVACY_REDIS_SERVER'],'everysec'],cwd=ROOT,stdin=sp.PIPE,stdout=sp.PIPE))
        stack.callback(redis.stdin.close)
        redis_port=int(redis.stdout.readline())
        report=scenario(root,stack,execute,redis_port,int(dbport),pw,programs,programs['gate'])
    return report


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    for field in ['upstream','candidate','previous','gate']:
        parser.add_argument(field,type=Path)
    args=parser.parse_args()
    print(json.dumps(run(args),indent=2))
