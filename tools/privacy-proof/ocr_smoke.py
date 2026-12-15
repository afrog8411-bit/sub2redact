"""Synthetic Linux benchmark. Never pass a user screenshot or production endpoint."""
import argparse
import base64
import contextlib
from concurrent.futures import ThreadPoolExecutor
from decimal import Decimal
import http.client
import http.server
import json
import os
from pathlib import Path
import secrets
import statistics
import subprocess
import threading
import time

import migration_smoke as m
from handoff import digest, public, require
from stack_smoke import HOST, MODEL, BACKEND

ADDRESS = 'sample@outlook.com'


class Provider(m.Provider):
    def do_POST(self):
        raw = self.rfile.read(int(self.headers['Content-Length']))
        content = json.loads(raw)['messages'][-1]['content']
        if isinstance(content, list):
            image = base64.b64decode(content[0]['image_url']['url'].split(',', 1)[1])
            self.server.images.append(image)
        body = json.dumps(dict(id='chatcmpl-test', object='chat.completion', model=MODEL,
            created=int(time.time()), choices=[dict(index=0, finish_reason='stop',
            message=dict(role='assistant', content='ok'))],
            usage=dict(prompt_tokens=17, completion_tokens=5, total_tokens=22))).encode()
        self.server.calls.append(1)
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length',str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def measure(root, stack, sql, redis_port, dbport, pw, programs, gate):
    provider=stack.enter_context(http.server.ThreadingHTTPServer((HOST,0),Provider))
    provider.calls,provider.images=[],[]
    threading.Thread(target=provider.serve_forever,daemon=True).start()
    stack.callback(provider.shutdown)
    upstream=f'http://{HOST}:{provider.server_port}'
    port=m.port()
    config=dict(server=dict(host=HOST,port=port),database=dict(host=HOST,port=dbport,user='postgres',dbname='postgres',
                password=pw,sslmode='disable'),redis=dict(host=HOST,port=redis_port),jwt=dict(secret=secrets.token_hex(32)),
                totp=dict(encryption_key=secrets.token_hex(32)),update=dict(proxy_url=upstream),
                pricing=dict(remote_url=upstream+'/prices',hash_url=upstream+'/hash',
                fallback_file=str(BACKEND/'resources/model-pricing/model_prices_and_context_window.json')))
    (root/'config.yaml').write_text(json.dumps(config))
    env=dict(DATA_DIR=str(root),HOME=str(root),TMPDIR=str(root),NO_PROXY=HOST,HTTP_PROXY=upstream,HTTPS_PROXY=upstream,
             GOMAXPROCS='3',GOMEMLIMIT='1300MiB',PATH=os.environ['PATH'])
    app=m.Service(root,programs['candidate'],env,stack.enter_context((root/'app.log').open('wb')))
    stack.callback(app.cleanup)
    def start():
        app.start()
        m.until(lambda:not app.stopped() and public(port,'/health')=={'status':'ok'},'startup',60)
    start()
    app.stop()
    key='sk-'+secrets.token_hex(24)
    password=secrets.token_hex(20)
    m.seed(sql,upstream,key,'sk-'+secrets.token_hex(24),password)
    sql("UPDATE users SET concurrency=30 WHERE email='fixture@example.invalid'; UPDATE accounts SET concurrency=30;")
    start()
    token=m.panel(port,'auth/login',dict(email='fixture@example.invalid',password=password))['access_token']
    policies=m.panel(port,'privacy/policies',token=token)
    require(policies['image_ocr_available'],'local OCR missing')
    policy=next(k for k in policies['keys'] if k['name']=='chat')
    require(not policy['image_ocr'],'unexpected opt-in')
    def toggle(on,version):
        with contextlib.closing(http.client.HTTPConnection(HOST,port,timeout=10)) as conn:
            conn.request('PUT','/api/v1/privacy/policies/'+str(policy['id']),
                         json.dumps(dict(mode='standard',version=version,image_ocr=on)),
                         {'Content-Type':'application/json','Authorization':'Bearer '+token})
            res=conn.getresponse()
            require(res.status==200 and json.loads(res.read())['data']['image_ocr']==on,'toggle')
    def request(url=None,expected=200):
        content='test' if url is None else [dict(type='image_url',image_url=dict(url=url))]
        data=json.dumps(dict(model=MODEL,messages=[dict(role='user',content=content)]))
        with contextlib.closing(http.client.HTTPConnection(HOST,port,timeout=45)) as conn:
            start=time.perf_counter()
            conn.request('POST','/v1/chat/completions',data,{'Content-Type':'application/json','Authorization':'Bearer '+key})
            res=conn.getresponse()
            body=res.read()
            require(res.status==expected,'HTTP '+str(res.status)+' expected '+str(expected))
            if expected==200:
                require(json.loads(body)['choices'][0]['message']['content']=='ok','response')
            return round((time.perf_counter()-start)*1000,2)
    original=programs['upstream'].read_bytes()
    url='data:image/png;base64,'+base64.b64encode(original).decode()
    def visible(image):
        result=subprocess.run(['tesseract','stdin','stdout','-l','eng+chi_sim'],input=image,capture_output=True,
                              env=dict(env,OMP_THREAD_LIMIT='1'),timeout=30,check=True)
        return ADDRESS.encode() in result.stdout
    require(visible(original),'synthetic email not readable')
    request(url)
    require(provider.images.pop()==original,'default altered image')
    toggle(True,0)
    request('https://example.invalid/remote.png',422)
    request('data:image/png;base64,YWJj',422)
    require(len(provider.calls)==1,'unreadable image forwarded')
    baseline=[request() for _ in range(10)]
    pid=app.proc.pid
    peak=[0,0,0]
    def rss(p):
        try:
            return int(Path(f'/proc/{p}/statm').read_text().split()[1])*os.sysconf('SC_PAGE_SIZE')
        except (OSError,ValueError,IndexError):
            return 0
    def sample():
        children=set()
        for path in Path(f'/proc/{pid}/task').glob('*/children'):
            with contextlib.suppress(OSError):
                children.update(path.read_text().split())
        active=sum(rss(child) for child in children)
        peak[:]=[max(peak[0],len(children)),max(peak[1],active),max(peak[2],rss(pid)+active)]
        return len(children)
    with ThreadPoolExecutor(max_workers=10) as pool:
        futures=[pool.submit(request,url) for _ in range(10)]
        during=[]
        overflow=False
        while not all(f.done() for f in futures):
            readers=sample()
            if readers==10 and not overflow:
                request(url,503)
                overflow=True
            if readers>0 and len(during)<30:
                during.append(request())
            time.sleep(.025)
        elapsed=[f.result() for f in futures]
    require(overflow and peak[0]==10,'did not observe 10 simultaneous readers')
    require(len(provider.images)==10 and all(b!=original for b in provider.images),'unmasked upload')
    for output in set(provider.images):
        require(not visible(output),'test address still readable')
    toggle(False,1)
    request(url)
    require(provider.images[-1]==original,'disabled image changed')
    count=len(provider.calls)
    m.until(lambda:int(sql('SELECT count(*) FROM usage_logs'))==count,'usage rows',12)
    app.stop()
    balance,cost,unique=sql("SELECT (SELECT balance FROM users WHERE email='fixture@example.invalid'),sum(actual_cost),count(distinct request_id) FROM usage_logs").split('|')
    require(Decimal(cost)>0 and Decimal(balance)+Decimal(cost)==10 and int(unique)==count,'billing')
    require(ADDRESS.encode() not in (root/'app.log').read_bytes(),'application log marker')
    return dict(environment='isolated_synthetic',sha256=digest(programs['candidate']),fixture_sha256=digest(programs['upstream']),
                peak_readers=peak[0],ocr_children_peak_rss_mib=round(peak[1]/2**20,2),
                gateway_plus_children_peak_rss_mib=round(peak[2]/2**20,2),
                image_ms=sorted(elapsed),baseline_text_ms=baseline,concurrent_text_ms=during,
                text_median_ms=[statistics.median(baseline),statistics.median(during)],
                verified_images=10,rejected=3,overflow_status=503,usage_rows=count,reconciled=True)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('candidate',type=Path)
    parser.add_argument('upstream',type=Path,help='synthetic PNG containing only test data')
    args=parser.parse_args()
    args.gate=args.previous=Path(__file__)
    print(json.dumps(m.run(args,measure),indent=2))
