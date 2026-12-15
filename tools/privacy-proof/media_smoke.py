"""Compare an upstream binary and a Sub2Redact candidate on disposable loopback infrastructure."""
import argparse
import base64
import contextlib
from decimal import Decimal
import http.client
import http.server
import json
import secrets
import struct
import threading
import zlib
from pathlib import Path

import migration_smoke as m
from handoff import public, require, digest
from stack_smoke import BACKEND, EMAIL, EMAIL_MARKER, HOST


def png(extra):
    def chunk(name,data):
        return struct.pack('>I',len(data))+name+data+struct.pack('>I',zlib.crc32(name+data))
    return (b'\x89PNG\r\n\x1a\n'+chunk(b'IHDR',struct.pack('>IIBBBBB',2,2,8,2,0,0,0))+
            (chunk(b'tEXt',b'Author\x00'+EMAIL.encode()) if extra else b'')+
            chunk(b'IDAT',zlib.compress(bytes(14)))+chunk(b'IEND',b''))


class Mock(m.Provider):
    def do_POST(self):
        raw=self.rfile.read(int(self.headers['Content-Length']))
        self.server.calls.append((self.path,raw,str(self.headers)))
        token=EMAIL_MARKER.search(raw.decode('utf8','ignore'))
        prompt=token[0] if token else EMAIL
        if 'generateContent' in self.path:
            result=dict(candidates=[dict(index=0,content=dict(role='model',parts=[dict(text=prompt)]),finishReason='STOP')],
                        usageMetadata=dict(promptTokenCount=12,candidatesTokenCount=3,totalTokenCount=15))
        elif '/images/' in self.path:
            result=dict(created=1710000000,data=[dict(b64_json=base64.b64encode(png(False)).decode(),revised_prompt=prompt)],
                        usage=dict(input_tokens=17,output_tokens=15,total_tokens=32))
        else:
            return self.send_error(422)
        body=json.dumps(result).encode()
        self.send_response(200)
        self.send_header('Content-Type','application/json')
        self.send_header('Content-Length',str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def exercise(root,stack,sql,redis_port,dbport,pw,programs,gate):
    provider=stack.enter_context(http.server.ThreadingHTTPServer((HOST,0),Mock))
    provider.calls=[]
    threading.Thread(target=provider.serve_forever,daemon=True).start()
    stack.callback(provider.shutdown)
    upstream=f'http://{HOST}:{provider.server_port}'
    back=m.port()
    config=dict(server=dict(host=HOST,port=back),database=dict(host=HOST,port=dbport,user='postgres',dbname='postgres',
                password=pw,sslmode='disable'),redis=dict(host=HOST,port=redis_port),jwt=dict(secret=secrets.token_hex(32)),
                totp=dict(encryption_key=secrets.token_hex(32)),update=dict(proxy_url=upstream),
                pricing=dict(remote_url=upstream+'/prices',hash_url=upstream+'/hash',
                fallback_file=str(BACKEND/'resources/model-pricing/model_prices_and_context_window.json')))
    (root/'config.yaml').write_text(json.dumps(config))
    env=dict(DATA_DIR=str(root),HOME=str(root),TMPDIR=str(root),NO_PROXY=HOST,HTTP_PROXY=upstream,HTTPS_PROXY=upstream,
             GOMAXPROCS='3',GOMEMLIMIT='1300MiB')
    key,google=['sk-'+secrets.token_hex(24) for _ in range(2)]
    report={}
    count=0
    for version in ['upstream','candidate']:
        log=stack.enter_context((root/(version+'.log')).open('wb'))
        app=m.Service(root,programs[version],env,log)
        stack.callback(app.cleanup)
        def start():
            app.start()
            m.until(lambda:not app.stopped() and public(back,'/health')=={'status':'ok'},'startup',60)
        start()
        if version=='upstream':
            app.stop()
            password=secrets.token_hex(20)
            m.seed(sql,upstream,key,google,password)
            sql("""UPDATE groups SET allow_image_generation=true WHERE name='chat';
                   UPDATE groups SET platform='gemini' WHERE name='socket';
                   UPDATE accounts SET platform='gemini',extra='{}' WHERE name='socket';""")
            start()
        protected=version=='candidate'
        if protected:
            # Exercise a dedicated image-only account sharing the same group as
            # the original chat account. Both point to the loopback fixture.
            app.stop()
            sql("""BEGIN;
                INSERT INTO accounts(name,platform,type,credentials,extra)
                    SELECT 'dedicated',platform,type,credentials,extra FROM accounts WHERE name='chat';
                INSERT INTO account_groups(account_id,group_id)
                    SELECT a.id,g.id FROM accounts a,groups g WHERE a.name='dedicated' AND g.name='chat';
                UPDATE groups SET image_account_ids=(SELECT jsonb_build_array(id) FROM accounts WHERE name='dedicated')
                    WHERE name='chat';
                COMMIT;""")
            if programs.get('preview'):
                uid=int(sql("SELECT id FROM users WHERE email='fixture@example.invalid'"))
                words=root/'synthetic-rules.json'
                words.write_text(json.dumps([dict(user_id=uid,words=['Nebula'],words_whole=True,
                    words_any_case=True,kinds=dict(ip=True),rules=[dict(prefix='zzx_')])]))
                config['gateway']=dict(privacy_words_file=str(words))
                (root/'config.yaml').write_text(json.dumps(config))
            start()
            if programs.get('preview'):
                token=m.panel(back,'auth/login',dict(email='fixture@example.invalid',password=password))['access_token']
                policies=m.panel(back,'privacy/policies',token=token)
                selected=next(k for k in policies['keys'] if k['name']=='chat')
                def check(text):
                    return m.panel(back,'privacy/preview',dict(key_id=selected['id'],text=text),token)
                result=check('NEBULA xNEBULA '+EMAIL+' server 42.38.52.87')
                require(result['action']=='masked' and 'xNEBULA' in result['text'] and
                        result['text'].count('NEBULA')==1 and EMAIL not in result['text'] and
                        '42.38.52.87' not in result['text'] and result['items']>=3,'preview did not match gateway policy')
                denied=check('zzx_1234abcd')
                require(denied['action']=='blocked' and not denied['text'],'preview credential')
                require(check('hello')['action']=='checked','preview no-hit')
                require(len(provider.calls)==count and int(sql('SELECT count(*) FROM usage_logs'))==count,'preview forwarded or billed')
                report['preview']=dict(masked=True,blocked=True,checked=True,usage_rows=0,upstream_calls=0)
        def post(path,body,ct='application/json',expected=200):
            nonlocal count
            auth={'x-goog-api-key':google} if path.startswith('/v1beta') else {'Authorization':'Bearer '+key}
            with contextlib.closing(http.client.HTTPConnection(HOST,back,timeout=25)) as conn:
                conn.request('POST',path,body if isinstance(body,bytes) else json.dumps(body),dict(auth,**{'Content-Type':ct}))
                res=conn.getresponse()
                raw=res.read()
                require(res.status==expected,f'{version} {path} HTTP {res.status} (expected {expected})')
            if expected!=200:
                require(len(provider.calls)==count,'rejection forwarded')
                return
            count+=1
            require(len(provider.calls)==count,'provider count')
            _,wire,headers=provider.calls[-1]
            # Check the prompt separately. The same synthetic address also
            # occurs in attachment metadata and must be preserved there.
            if path.endswith('/edits'):
                require(png(True) in wire and (EMAIL+'.png').encode() in wire, 'attachment changed')
                wire=wire.replace(png(True),b'').replace((EMAIL+'.png').encode(),b'')
            if path==googlepath:
                inline=json.loads(wire)['contents'][0]['parts'][1]['inlineData']
                require(base64.b64decode(inline['data'])==EMAIL.encode(), 'text attachment changed')
            require((EMAIL.encode() in wire)==(not protected),'unexpected prompt visibility')
            if protected:
                require(EMAIL_MARKER.search(wire.decode('utf8','ignore')) and EMAIL not in headers and
                        google not in headers and key not in headers,'unprotected metadata')
            require(EMAIL in json.dumps(json.loads(raw)),'visible reply not restored')
        googlepath='/v1beta/models/gemini-2.5-flash:generateContent'
        model='gpt-image-1'
        generation='/v1/images/generations'
        post(generation,dict(model=model,prompt=EMAIL,size='1024x1024'))
        boundary='client-private'
        parts=[]
        for field,value in [('model',model),('prompt',EMAIL)]:
            parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="{field}"\r\n\r\n{value}\r\n'.encode())
        parts.append(f'--{boundary}\r\nContent-Disposition: form-data; name="image"; filename="{EMAIL}.png"\r\nContent-Type: image/png\r\n\r\n'.encode()+png(True)+f'\r\n--{boundary}--\r\n'.encode())
        post('/v1/images/edits',b''.join(parts),'multipart/form-data; boundary='+boundary)
        post(googlepath,dict(contents=[dict(role='user',parts=[dict(text=EMAIL),dict(inlineData=dict(mimeType="text/plain",data=base64.b64encode(EMAIL.encode()).decode()))])]))
        if protected:
            post(generation,dict(model=model,prompt='API_KEY=sk-'+'Sample12'*5),expected=403)
            post('/v1/images/edits',dict(model=model,prompt=EMAIL,image='file:///unsupported'),expected=422)
            post(googlepath,dict(contents=[dict(role='user',parts=[dict(fileData=dict(fileUri='https://example.invalid'))])]),expected=422)
        m.until(lambda:int(sql('SELECT count(*) FROM usage_logs'))==count,'usage count',12)
        app.stop()
        balance,cost,unique=sql("SELECT (SELECT balance FROM users WHERE email='fixture@example.invalid'),sum(actual_cost),count(distinct request_id) FROM usage_logs").split('|')
        require(Decimal(cost)>0 and Decimal(balance)+Decimal(cost)==10 and int(unique)==count,'billing')
        if protected:
            require(EMAIL.encode() not in (root/(version+'.log')).read_bytes(),'application log marker')
            require(sql("SELECT count(*) FROM usage_logs l JOIN accounts a ON l.account_id=a.id WHERE a.name='dedicated' AND l.image_count>0")=='2','image account routing')
        report[version]=dict(sha256=digest(programs[version]),successful=3,raw_prompt_email_visible=not protected,attachment_bytes_preserved=True,
                             blocked=3 if protected else 0,reconciled=True)
    return dict(environment='isolated_synthetic',routes=['images/generations','images/edits','gemini generateContent'],
                versions=report,total_usage_rows=count)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('upstream',type=Path)
    parser.add_argument('candidate',type=Path)
    parser.add_argument('--preview',action='store_true')
    args=parser.parse_args()
    args.gate=args.previous=Path(__file__)
    def scenario(root,stack,sql,redis_port,dbport,pw,programs,gate):
        programs['preview']=args.preview
        return exercise(root,stack,sql,redis_port,dbport,pw,programs,gate)
    print(json.dumps(m.run(args,scenario),indent=2))
