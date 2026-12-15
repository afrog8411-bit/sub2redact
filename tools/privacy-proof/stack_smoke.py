"""Windows or Linux: python tools/privacy-proof/stack_smoke.py [path/to/sub2redact-rc.exe]."""
import contextlib
import datetime
import gzip
import hashlib
import claude_probe
import codex_probe
import stack_programming
from concurrent.futures import ThreadPoolExecutor
import re
import http.client
import http.server
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess as sp
import sys
import tempfile
import threading
import time

ROOT = Path(__file__).resolve().parents[2]
BACKEND = ROOT / 'backend'
DOCKER = 'docker.cmd' if os.name == 'nt' else 'docker'
HOST = '127.0.0.1'
MODEL = 'gpt-4.1-mini'
EMAIL_MARKER = re.compile(r'\{\{EMAIL_[a-z2-7]{8}\}\}')
MARKER = re.compile(r'\{\{(EMAIL|PHONE|PERSON|ADDRESS|TERM)_[a-z2-7]{8}\}\}')
EMAIL = 'stack-smoke-91f234bd@outlook.com'


def check(ok, message):
    if not ok:
        raise RuntimeError(message)


def docker(*args, sql=None):
    try:
        result = sp.run([DOCKER,*args],input=sql.encode('utf8') if sql is not None else None,
                        capture_output=True,check=True,timeout=45)
        return result.stdout.decode('utf8').strip()
    except (OSError,sp.SubprocessError,UnicodeError) as error:
        # Docker arguments include the synthetic database password. Stderr
        # may contain query data or a Windows launcher message in UTF-16.
        raise RuntimeError(f'isolated Docker {args[0]} failed ({type(error).__name__})') from None


def wait_postgres(cid):
    # This only checks the temporary DB startup, never replays an API request.
    for _ in range(40):
        try:
            result = sp.run([DOCKER,'exec',cid,'pg_isready','-h',HOST],capture_output=True,timeout=10)
        except sp.TimeoutExpired:
            raise RuntimeError('Docker readiness command exceeded 10s') from None
        if result.returncode == 0 and b'accepting connections' in result.stdout:
            return
        time.sleep(.25)
    raise RuntimeError('PostgreSQL startup timeout')


class Echo(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        self.send_response(204 if self.path == '/fixture-health' else 404)
        self.end_headers()

    def do_POST(self):
        arrival = time.monotonic()
        raw = self.rfile.read(int(self.headers['Content-Length']))
        self.server.calls.append((self.path, raw, str(self.headers)))
        if getattr(self.server, 'fail_once', False):
            code = self.server.fail_once
            self.server.fail_once = None
            self.send_response(code)
            if code == 429:
                self.send_header('Retry-After','10')
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(b'{"error":{"message":"stack-smoke-upstream-error@example.invalid"}}')
            return
        if self.path == '/v1/responses':
            if hasattr(self.server, 'goal_fixture'):
                return self.server.goal_fixture.respond(self, raw)
            tokens = EMAIL_MARKER.findall(json.dumps(json.loads(raw)['input']))
            if not tokens or b'probe@outlook.com' in raw:
                return self.send_error(422)
            self.send_response(200)
            self.send_header('Content-Type','text/event-stream')
            self.end_headers()
            item=dict(id='msg_test',type='message',role='assistant',content=[])
            response=dict(id='resp_test',object='response',status='in_progress',output=[])
            def emit(kind,**fields):
                data=json.dumps(dict(type='response.'+kind,**fields))
                self.wfile.write(f'data: {data}\n\n'.encode())
            emit('created',response=response)
            emit('output_item.added',output_index=0,item=item)
            emit('output_text.delta',item_id=item['id'],output_index=0,content_index=0,delta=tokens[-1])
            item['content']=[dict(type='output_text',text=tokens[-1],annotations=[])]
            emit('output_item.done',output_index=0,item=item)
            response.update(output=[item],status='completed',usage=dict(input_tokens=12,output_tokens=3,total_tokens=15))
            emit('completed',response=response)
            return
        if self.path.partition('?')[0] == '/v1/messages/count_tokens':
            self.send_response(200)
            self.send_header('Content-Type', 'application/json')
            self.end_headers()
            self.wfile.write(b'{"input_tokens":73}')
            return
        if self.path.partition('?')[0] == '/v1/messages':
            tokens = EMAIL_MARKER.findall(json.dumps(json.loads(raw)['messages']))
            if not tokens or b'probe@outlook.com' in raw:
                return self.send_error(422)
            self.send_response(200)
            self.send_header('Content-Type','text/event-stream')
            self.end_headers()
            path = getattr(self.server, 'read_path', None)
            turn = getattr(self.server, 'tool_turn', 0)
            if path and b'tool_result' in raw:
                blocks = json.loads(raw)['messages'][-1]['content']
                results = [b for b in blocks if b.get('type') == 'tool_result' and
                           b.get('tool_use_id') == f'toolu_fixture{turn}' and not b.get('is_error')]
                check(b'file-contact' not in raw, 'unmasked result')
                if len(results) != 1:
                    reasons = [k for k in ('permission','denied','unchanged','not modified','already','error','not found','invalid','read','edit','same','failed') if k in json.dumps(blocks).lower()]
                    print('tool failure', turn, reasons, flush=True)
                    for event in claude_probe.events():
                        self.wfile.write(f"event: {event['type']}\ndata: {json.dumps(event)}\n\n".encode())
                    return
                if turn != 1:
                    label = 'fixture-data' if turn == 0 else 'updated-data'
                    check(label in json.dumps(results), 'missing Read output')
                    tokens = EMAIL_MARKER.findall(json.dumps(results))
                    check(tokens, 'missing masked email')
                turn += 1
                self.server.tool_turn = turn
                if not self.server.edit_probe or turn == 3:
                    self.server.read_path = path = None
            for event in claude_probe.events(path, turn):
                if event['type']=='content_block_delta' and not path:
                    event['delta']['text']=tokens[-1]
                self.wfile.write(f"event: {event['type']}\ndata: {json.dumps(event)}\n\n".encode())
            return
        if self.path != '/v1/chat/completions':
            return self.send_error(404)
        if stack_programming.respond(self, raw, MODEL, EMAIL):
            return
        messages = json.loads(raw)['messages']
        text = messages[-1]['content']
        result = dict(id='chatcmpl-smoke', object='chat.completion', model=MODEL,
                      created=int(time.time()), choices=[dict(index=0, finish_reason='stop',
                      message=dict(role='assistant', content=text))],
                      usage=dict(prompt_tokens=17, completion_tokens=5, total_tokens=22))
        if text.startswith('Tool replay '):
            token = text.removeprefix('Tool replay ')
            if not EMAIL_MARKER.fullmatch(token):
                return self.send_error(422)
            fn = dict(name='fixture_lookup', arguments=json.dumps({'email':token}))
            result['choices'][0].update(finish_reason='tool_calls',message=dict(role='assistant',content=None,
                tool_calls=[dict(id='call_synthetic',type='function',function=fn)]))
        body = json.dumps(result).encode()
        if hasattr(self.server, 'timings'):
            # The two concurrent synthetic requests have distinct KiB sizes.
            self.server.timings[len(text)//1024] = (arrival, time.monotonic())
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def request(port, path, key=None, text=EMAIL, expected=200, payload=None, metadata=None, compressed=False):
    with contextlib.closing(http.client.HTTPConnection(HOST, port, timeout=10)) as client:
        if key:
            body = payload or dict(model=MODEL, messages=[dict(role='user', content='Echo ' + text)])
            headers = {'Content-Type':'application/json', 'Authorization':'Bearer '+key, **(metadata or {})}
            wire = json.dumps(body).encode()
            if compressed:
                wire = gzip.compress(wire)
                headers['Content-Encoding'] = 'gzip'
            client.request('POST', path, wire, headers)
        else:
            client.request('GET', path)
        response = client.getresponse()
        data = response.read()
        if response.status != expected:
            try:
                error=json.loads(data).get('error',{})
                code=error.get('type','unknown')
                for reason in ['no available', 'no eligible', 'overloaded', 'billing', 'concurrency', 'rate limit', 'upstream', 'no healthy', 'unavailable', 'no account', 'capacity']:
                    if reason in str(error.get('message','')).lower():
                        print('gateway error category',reason,flush=True)
                        break
            except (ValueError,AttributeError):
                code='unparsed'
            if not isinstance(code,str) or not re.fullmatch('[a-z_]{1,45}',code):
                code='unknown'
            raise RuntimeError(f'{path} HTTP {response.status} {code}')
        return json.loads(data)


def verify_public_build(port, binary, proof_source=None):
    with contextlib.closing(http.client.HTTPConnection(HOST, port, timeout=10)) as client:
        client.request('GET', '/api/v1/privacy/build')
        response = client.getresponse()
        check(response.status == 200 and response.getheader('Cache-Control') == 'no-store',
              'public build metadata missing or cacheable')
        body = json.loads(response.read())
    data = body.get('data')
    check(body.get('code') == 0 and isinstance(data, dict) and
          set(data) == {'binary_sha256','commit','receipt_match','tested_utc'}, 'public build fields')
    with binary.open('rb') as f:
        check(data['binary_sha256'] == hashlib.file_digest(f,'sha256').hexdigest(), 'running digest differs')
    check(data['commit'] == '' or re.fullmatch('[0-9a-f]{40}', data['commit']), 'invalid build revision')
    if proof_source:
        source = json.loads(proof_source.read_bytes())
        check(data['receipt_match'] is True and source['build']['commit'] == data['commit']
              and source['executable_sha256'] == data['binary_sha256']
              and datetime.datetime.fromisoformat(data['tested_utc']) == datetime.datetime.fromisoformat(source['tested_utc']),
              'server rejected or misidentified matching receipt')
    else:
        check(data['receipt_match'] is False and data['tested_utc'] == '', 'unverified receipt shown as verified')
    return dict(commit=data['commit'], binary_checked=True, receipt_match=data['receipt_match'],
                tested_utc=data['tested_utc'])


def verify_count_tokens(port, key, echo, sql, baseline):
    probe = dict(model=claude_probe.MODEL, system=EMAIL, metadata=dict(user_id=EMAIL),
                 messages=[dict(role='user', content=EMAIL)])
    before = len(echo.calls)
    expected = None
    for path in ('/v1/messages/count_tokens', '/messages/count_tokens?beta=true'):
        index = len(echo.calls)
        reply = request(port, path, key, payload=probe, compressed=True)
        check(reply == {'input_tokens':73} and len(echo.calls)==index+1, 'count reply')
        target, raw, headers = echo.calls[index]
        frame = json.loads(raw)
        check(target.partition('?')[0] == '/v1/messages/count_tokens' and 'metadata' not in frame
              and EMAIL not in json.dumps(frame)+headers and key not in headers, 'count egress')
        tag = frame['system']
        check(EMAIL_MARKER.fullmatch(tag)
              and frame['messages'][0]['content']==tag and expected in (None, tag), 'count scope')
        expected = tag
        secret = dict(probe, system='API_KEY=sk-'+'Sample12'*5)
        request(port, path, key, expected=403, payload=secret)
        request(port, path, key, expected=422, payload=dict(probe, stream=True))
        check(len(echo.calls)==index+1, 'rejected count request reached upstream')
    rows = sql("SELECT count(*) FROM usage_logs WHERE api_key_id=(SELECT id FROM api_keys WHERE name='claude')")
    check(rows == str(baseline), 'count billed')
    print('count_tokens aliases: compressed, masked, credential/unsupported rejected, no billing')
    return dict(forwarded=len(echo.calls)-before, denied=4, usage_delta=0)


def verify_metadata(port, key, echo):
    path = '/v1/chat/completions'
    for name, value in [('User-Agent', 'SyntheticClient/1.2.3 (' + EMAIL + ')'),
                        ('Accept-Language', 'en, ' + EMAIL),
                        ('Originator', 'Project Dawn'),
                        ('X-Stainless-Runtime', 'API_KEY=sk-' + 'Sample12'*5)]:
        before = len(echo.calls)
        try:
            denied = request(port, path, key, 'Header check', expected=403, metadata={name: value})
        except RuntimeError:
            print('metadata failure', name, 'forwarded', len(echo.calls)-before,
                  'value in upstream headers', any(value in headers for _, _, headers in echo.calls[before:]))
            raise
        check(denied['error']['type'] == 'privacy_blocked' and len(echo.calls)==before,
              'metadata rejection failed')
    print('unsafe client headers rejected before forwarding')


def verify_prefix(port, key, other, echo, sql):
    sibling = 'sk-' + secrets.token_hex(20)
    sql(f"""INSERT INTO api_keys(user_id,key,name,group_id)
          SELECT user_id,'{sibling}','sibling',group_id FROM api_keys WHERE name='smoke';""")
    def counts():
        return [int(v) for v in sql("SELECT count(l.id) FROM api_keys k LEFT JOIN usage_logs l ON l.api_key_id=k.id WHERE k.name IN ('smoke','second','sibling') GROUP BY k.name ORDER BY k.name").splitlines()]
    check(counts() == [4, 0, 5], 'prefix initial billing')
    history = 'Contact ' + EMAIL + '\n' + 'return page(items, limit)\n' * 5000
    calls = []
    routing = []
    for account, suffix in [(key, 'one'), (key, 'two'), (other, 'two'), (sibling, 'two')]:
        last = suffix + ' ' + EMAIL
        body = dict(model=MODEL, messages=[dict(role='system', content=history),
                                           dict(role='user', content=last)])
        if os.getenv('PRIVACY_CACHE_SCOPE') == '1':
            body['prompt_cache_key'] = EMAIL
        before = len(echo.calls)
        reply = request(port, '/v1/chat/completions', account, payload=body)
        check(len(echo.calls) == before + 1 and reply['choices'][0]['message']['content'] == last,
              'prefix reply or count')
        _, wire, headers = echo.calls[-1]
        frame = json.loads(wire)
        messages = frame['messages']
        if 'prompt_cache_key' in body:
            hint = frame.get('prompt_cache_key')
            check(isinstance(hint,str) and re.fullmatch(r'sr_[a-f0-9]{32}',hint)
                  and EMAIL not in json.dumps(frame), 'unsafe or missing scoped cache key')
            routing.append(hint)
        check(EMAIL not in json.dumps(messages) + headers and account not in headers, 'prefix leak')
        tokens = EMAIL_MARKER.findall(messages[0]['content'])
        check(len(tokens) == 1 and messages[0]['content'].replace(tokens[0], EMAIL) == history
              and messages[-1]['content'].replace(tokens[0], EMAIL) == last, 'prefix mismatch')
        calls.append((wire, tokens[0]))
    if os.getenv('PRIVACY_CACHE_SCOPE') == '1':
        check(len(routing)==4 and routing[0]==routing[1] and len(set(routing))==3,
              'cache key not stable or not isolated')
        print('scoped cache hints verified at synthetic upstream')
    prefix = len(os.path.commonprefix([calls[0][0], calls[1][0]]))
    check(prefix >= len(history.encode()) and calls[0][1] == calls[1][1] and len({token for _, token in calls}) == 3,
          'unstable prefix or shared marker')
    for _ in range(25):
        actual = counts()
        if actual == [5, 1, 7]:
            break
        time.sleep(.25)
    check(actual == [5, 1, 7], 'prefix per-key billing')
    print('reusable wire prefix bytes', prefix, 'distinct cross-user markers')
    return dict(shared_bytes=prefix, history_bytes=len(history.encode()), isolated=True, distinct_keys=3, usage_delta=[2, 1, 1])


def verify_tool_replay(port, key, other, echo):
    path = '/v1/chat/completions'
    history = [dict(role='user', content='Tool replay '+EMAIL)]
    body = dict(model=MODEL, messages=history, tools=[dict(type='function',function=dict(
        name='fixture_lookup',parameters=dict(type='object',properties=dict(email=dict(type='string')))))])
    before = len(echo.calls)
    first = request(port,path,key,payload=body)['choices'][0]['message']
    fn = first['tool_calls'][0]['function']
    token = json.loads(fn['arguments'])['email']
    check(EMAIL_MARKER.fullmatch(token) and EMAIL not in fn['arguments'],'unexpected tool argument')
    history.extend([first, dict(role='tool',tool_call_id='call_synthetic',content='Result '+EMAIL)])
    request(port,path,other,expected=422,payload=body)
    second = request(port,path,key,payload=body)['choices'][0]['message']['content']
    check(second=='Result '+EMAIL and len(echo.calls)==before+2,'tool history isolation')
    outbound = json.dumps(json.loads(echo.calls[-1][1]))
    check(EMAIL not in outbound and outbound.count(token)==3,'tool history egress')
    print('two-turn tool history: current scope restored, unrelated key rejected before forwarding')


def verify_update_guard(port, sql, binary):
    # Disposable admin on the isolated test cluster only. Refuse to probe older builds.
    password = secrets.token_hex(24)
    sql(f"""INSERT INTO users(email,password_hash,role) VALUES
        ('admin-test@example.invalid',crypt('{password}',gen_salt('bf',10)),'admin');""")
    with binary.open('rb') as f:
        initial = hashlib.file_digest(f, 'sha256').hexdigest()
    with contextlib.closing(http.client.HTTPConnection(HOST, port, timeout=10)) as client:
        headers = {'Content-Type':'application/json'}
        client.request('POST', '/api/v1/auth/login', json.dumps(dict(email='admin-test@example.invalid', password=password)), headers)
        response = client.getresponse()
        check(response.status == 200, 'admin login failed')
        headers['Authorization'] = 'Bearer ' + json.loads(response.read())['data']['access_token']
        prefix = '/api/v1/admin/system/'
        client.request('GET', prefix+'rollback-versions', headers=headers)
        response = client.getresponse()
        check(response.status == 423 and b'ADMIN_COMPLIANCE_ACK_REQUIRED' in response.read(),
              f'expected initial admin guard, got {response.status}')
        # Synthetic test state only, in the throwaway PostgreSQL fixture.
        sql("""INSERT INTO settings(key,value) SELECT 'admin_compliance_acknowledgement:'||id,
            json_build_object('version','v2026.06.10','admin_user_id',id)::text
            FROM users WHERE email='admin-test@example.invalid';""")
        client.request('GET', prefix+'rollback-versions', headers=headers)
        response = client.getresponse()
        check(response.status == 200 and json.loads(response.read())['data']['versions'] == [], 'rollback list')
        for endpoint, payload in [('update', {}), ('rollback', {}), ('rollback', {'version':'0.2.28'})]:
            headers['Idempotency-Key'] = secrets.token_hex(16)
            client.request('POST', prefix+endpoint, json.dumps(payload), headers)
            response = client.getresponse()
            data = response.read()
            check(response.status == 403 and b'PRIVACY_UPDATE_DISABLED' in data, f'update protection {endpoint} status {response.status}')
    with binary.open('rb') as f:
        check(initial == hashlib.file_digest(f, 'sha256').hexdigest(), 'candidate changed')
    print('admin update, backup and release rollback rejected, executable unchanged')


def verify_panel(port, sql):
    # Only temporary users in the newly-created isolated PostgreSQL cluster.
    password = secrets.token_hex(20)
    sql(f"""CREATE EXTENSION IF NOT EXISTS pgcrypto;
        UPDATE users SET password_hash=crypt('{password}',gen_salt('bf',10))
        WHERE email IN ('user@example.invalid','second@example.invalid');""")
    tokens=[]
    for user, counts in [('user',(6,5,1)),('second',(4,4,0))]:
        with contextlib.closing(http.client.HTTPConnection(HOST,port,timeout=10)) as client:
            client.request('POST','/api/v1/auth/login',json.dumps(dict(email=user+'@example.invalid',password=password)),{'Content-Type':'application/json'})
            response = client.getresponse()
            check(response.status==200, f'login failed {response.status}')
            token=json.loads(response.read())['data']['access_token']
            tokens.append(token)
            client.request('GET','/api/v1/privacy/summary',headers={'Authorization':'Bearer '+token})
            response=client.getresponse()
            check(response.status==200 and 'no-store' in response.getheader('Cache-Control',''),'summary unavailable')
            stats=json.loads(response.read())['data']
            check(tuple(stats[k] for k in ['checked','masked','blocked'])==counts,'wrong account summary')
            check(len(stats['daily'])==7 and stats['protocols'][0]['protocol']=='chat','summary shape')
    request(port,'/api/v1/privacy/summary',expected=401)
    print('signed-in privacy summaries isolated, unauthenticated request rejected')
    return tokens


def verify_policies(port, tokens, keys, echo, enabled):
    def panel(user, key_id=None, mode='standard', version=0, expected=200):
        url='/api/v1/privacy/policies'
        headers={'Authorization':'Bearer '+tokens[user],'Content-Type':'application/json'}
        with contextlib.closing(http.client.HTTPConnection(HOST,port,timeout=10)) as client:
            if key_id is None:
                client.request('GET',url,headers=headers)
            else:
                client.request('PUT',url+'/'+str(key_id),json.dumps(dict(mode=mode,version=version)),headers)
            r=client.getresponse()
            raw=r.read()
            check(r.status==expected,f'policy API returned {r.status}, expected {expected}')
            check(all(k.encode() not in raw for k in keys),'policy contained key')
            return json.loads(raw).get('data')
    data=panel(0)
    check(data['enhanced_available']==enabled,'wrong model state')
    expected_names = {'smoke','sibling'}
    if os.getenv('PRIVACY_CLAUDE') == '1' or os.getenv('PRIVACY_PROTOCOL_FIXTURES') == '1':
        expected_names.add('claude')
    if os.getenv('PRIVACY_CODEX_EXE') or os.getenv('PRIVACY_PROTOCOL_FIXTURES') == '1':
        expected_names.add('codex')
    entries = data['keys']
    check(len(entries) == len(expected_names) and {k['name'] for k in entries} == expected_names, 'key list isolation')
    check(all(k['mode']=='standard' and k['version']==0 for k in entries),'initial policy')
    kid = next(k['id'] for k in entries if k['name']=='smoke')
    panel(1,kid,expected=404)
    panel(0,kid,'off',expected=400)
    if not enabled:
        panel(0,kid,'enhanced',expected=503)
    else:
        check(panel(0,kid,'enhanced')['version']==1,'first update')
        panel(0,kid,'standard',0,409)
        phrase = '明早和欧阳知微一起去。'
        reply = request(port, '/v1/chat/completions',keys[0],phrase)
        wire = json.loads(echo.calls[-1][1])['messages'][-1]['content']
        check('欧阳知微' not in wire and MARKER.search(wire), 'enhanced contact egress')
        check(reply['choices'][0]['message']['content']=='Echo '+phrase,'enhanced contact restore')
        before=len(echo.calls)
        request(port,'/v1/chat/completions',keys[0], 'x'*9000,503)
        check(len(echo.calls)==before,'over-limit enhanced request forwarded')
        check(panel(1)['keys'][0]['mode']=='standard','other account changed')
        request(port,'/v1/chat/completions',keys[1], 'x'*9000)
        if not os.getenv('PRIVACY_ROLLBACK_EXE'):
            check(panel(0,kid,'standard',1)['version']==2,'reset policy')
    term='QuartzDawnFixture'
    if enabled and os.getenv('PRIVACY_ROLLBACK_EXE'):
        before=len(echo.calls)
        request(port,'/v1/chat/completions',keys[0],term,403)
        check(len(echo.calls)==before,'model secret verdict overridden by dictionary')
        term='Project Dawn'
    for index,key in enumerate(keys):
        reply=request(port,'/v1/chat/completions',key,term)
        check(reply['choices'][0]['message']['content']=='Echo '+term,'word list restore')
        check((term.encode() in echo.calls[-1][1])==bool(index),'word list isolation')
    print('policy checks: scoped words, access, default and model availability',enabled)
    return panel, kid


def verify_rollback_policy(port, panel, kid, keys, echo, sql):
    path = '/v1/chat/completions'
    term = 'Project Dawn'
    phrase = '明早和欧阳知微一起去。'

    def verify_state():
        data = panel(0)
        entries = [k for k in data['keys'] if k['id'] == kid]
        check(data['enhanced_available'] and len(entries) == 1 and
              (entries[0]['mode'], entries[0]['version']) == ('enhanced', 1),
              'enhanced policy unavailable or changed')

    verify_state()
    panel(0, kid, 'standard', 0, 409)
    verify_state()
    before = len(echo.calls)
    # Break only policy lookups in the disposable cluster. Keep auth, usage
    # and the rest of PostgreSQL live to distinguish a gateway-wide outage.
    sql('ALTER TABLE privacy_key_policy RENAME TO smoke_policy_offline')
    try:
        panel(0, expected=503)
        panel(0, kid, 'standard', 1, 503)
        for key in keys:
            blocked = request(port, path, key, phrase, 503)
            check(blocked['error']['type'] == 'privacy_unavailable', 'unexpected denial reason')
            check(len(echo.calls) == before, 'policy database failure forwarded traffic')
    finally:
        sql('ALTER TABLE smoke_policy_offline RENAME TO privacy_key_policy')
    verify_state()
    request(port, path, keys[0], 'x'*9000, 503)
    request(port, path, keys[0], 'API_KEY=sk-'+('Sample12'*5), 403)
    check(len(echo.calls) == before, 'blocked rollback probes reached upstream')
    for key, text, secret in [(keys[0], term, term), (keys[0], phrase, '欧阳知微'),
                              (keys[1], term+' '+EMAIL, EMAIL)]:
        count = len(echo.calls)
        result = request(port, path, key, text)
        check(len(echo.calls) == count+1, 'rollback upstream count')
        _, raw, headers = echo.calls[-1]
        body = json.loads(raw)
        content = body['messages'][-1]['content']
        check(secret not in json.dumps(body, ensure_ascii=False)+headers and MARKER.search(content),
              'rollback masking failed')
        if key == keys[1]:
            check(term in content, 'word list crossed accounts')
        check(result['choices'][0]['message']['content'] == 'Echo '+text, 'rollback restore failed')
    return len(echo.calls)-before


def check_gateway_logs(directory, needles):
    # Scan the actual application file sink and every rotated segment. Reject
    # missing data, partial reads and oversized samples instead of reporting a pass.
    files = list(directory.iterdir())
    check((directory/'gateway.log').is_file() and bool(files), 'no application file sink')
    active = False
    for file in files:
        check(not file.is_symlink() and file.is_file(), 'unexpected log entry')
        opener = gzip.open if file.suffix == '.gz' else open
        with opener(file, 'rb') as f:
            content = f.read((64 << 20) + 1)
        check(0 < len(content) <= (64 << 20), 'missing or oversized application log')
        active |= b'/v1/chat/completions' in content
        check(not any(token.encode() in content for token in needles), 'file sink retention')
    check(active, 'no gateway traffic in file log')
    return len(files)


def restore_fixture(cid, sql):
    # Keep the archive in the disposable cluster's tmpfs. Never read a host DSN.
    archive = '/var/lib/postgresql/data/synthetic.dump'
    target = 'privacy_restore'
    query = """SELECT (SELECT count(*) FROM schema_migrations),
        (SELECT count(*) FROM usage_logs),
        (SELECT count(*) FROM privacy_key_policy),
        (SELECT md5(string_agg(key_id||':'||mode||':'||version, ',' ORDER BY key_id)) FROM privacy_key_policy),
        (SELECT md5(string_agg(md5(row_to_json(u)::text), ',' ORDER BY id)) FROM usage_logs u),
        (SELECT count(*) FROM privacy_daily_stats);"""
    before = sql(query)
    docker('exec', cid, 'pg_dump', '-U', 'postgres', '-Fc', '-f', archive, 'postgres')
    docker('exec', cid, 'createdb', '-U', 'postgres', target)
    docker('exec', cid, 'pg_restore', '-U', 'postgres', '--exit-on-error', '-d', target, archive)
    after = docker('exec', '-i', cid, 'psql', '-XqAt', '-v', 'ON_ERROR_STOP=1',
                   '-U', 'postgres', '-d', target, sql=query)
    check(before == after, 'restored counters or policies differ')
    migrations, usage, policies, _, _, stats = after.split('|')
    check(min(map(int, (migrations, usage, stats))) > 0, 'empty restored tables')
    restored = sp.run([DOCKER,'exec',cid,'pg_dump','--data-only','-U','postgres',target],
                      capture_output=True,check=True,timeout=60).stdout
    check(b'COPY public.usage_logs' in restored and b'COPY public.privacy_daily_stats' in restored,
          'missing restored data')
    return restored, dict(migrations=int(migrations), usage=int(usage), policies=int(policies),
                          stats_rows=int(stats), policy_digest_matched=True, usage_digest_matched=True)


def run(stack, tmp, binary):
    real = os.getenv('PRIVACY_REDIS_SERVER')
    policy = os.getenv('PRIVACY_REDIS_FSYNC', 'always')
    check(policy in ('always','everysec'), 'unknown Redis fsync policy')
    if real:
        command = ['python3','-I','-B','tools/privacy-proof/stack_real_redis.py',real,policy]
        if os.name == 'nt':
            command = ['wsl.exe','-d',os.getenv('PRIVACY_WSL_DISTRO','AssetPiValidation'),'--exec',*command]
        work = ROOT
    else:
        helper = tmp / 'mini.exe'
        sp.run(['go', 'build', '-mod=readonly', '-o', helper, Path(__file__).with_name('stack_redis.go').resolve()],
               cwd=BACKEND, env=dict(os.environ, GOPROXY='off'), check=True)
        command = [helper]
        work = tmp
    redis = stack.enter_context(sp.Popen(command, cwd=work, stdin=sp.PIPE, stdout=sp.PIPE))
    stack.callback(redis.stdin.close)
    redis_port = int(redis.stdout.readline())
    echo = stack.enter_context(http.server.ThreadingHTTPServer((HOST, 0), Echo))
    echo.calls = []
    threading.Thread(target=echo.serve_forever, daemon=True).start()
    stack.callback(echo.shutdown)
    upstream = f'http://{HOST}:{echo.server_port}'
    password = secrets.token_hex(24)
    label = 'sub2redact.smoke=' + secrets.token_hex(16)
    def cleanup_db():
        ids = docker('ps','-aq','--no-trunc','--filter','label='+label).splitlines()
        for container in ids:
            check(re.fullmatch('[a-f0-9]{64}',container), 'invalid test container id')
            docker('rm','-fv',container)
    stack.callback(cleanup_db)
    resources = os.getenv('PRIVACY_STACK_RESOURCES') == '1'
    if resources:
        check(sys.platform == 'linux' and real and os.getenv('PRIVACY_SOAK_SECONDS')
              and os.sched_getaffinity(0) == {0,1,2}, 'resource check requires Linux taskset -c 0-2, local Redis and soak')
    cpus = ['--cpuset-cpus=0-2'] if resources else []
    cid = docker('create', '--pull=never', '--label', label, *cpus, '--tmpfs',
                 '/var/lib/postgresql/data:rw,size=256m','-p', '127.0.0.1::5432',
                 '-e', 'POSTGRES_PASSWORD=' + password, 'pgvector/pgvector:pg16')
    check(re.fullmatch(r"[a-f0-9]{64}", cid), "invalid test container id")
    docker('start',cid)
    host, port = docker('port', cid, '5432/tcp').split(':')
    check(host == HOST, 'PostgreSQL is not loopback-only')

    def sql(query):
        return docker('exec', '-i', cid, 'psql', '-XqAt', '-v', 'ON_ERROR_STOP=1',
                      '-U', 'postgres', sql=query + '\n')

    wait_postgres(cid)
    with socket.socket() as s:
        s.bind((HOST, 0))
        app_port = s.getsockname()[1]
    prices = BACKEND / 'resources/model-pricing/model_prices_and_context_window.json'
    (tmp/'logs').mkdir()
    config = dict(server=dict(host=HOST, port=app_port),
                  log=dict(output=dict(to_file=True, to_stdout=True, file_path='logs/gateway.log')),
                  gateway=dict(log_upstream_error_body=True),
                  database=dict(host=host, port=int(port), user='postgres', dbname='postgres',
                                password=password, sslmode='disable'),
                  redis=dict(host=HOST, port=redis_port), jwt=dict(secret=secrets.token_hex(32)),
                  totp=dict(encryption_key=secrets.token_hex(32)),
                  update=dict(proxy_url=upstream),
                  pricing=dict(remote_url=upstream+'/prices', hash_url=upstream+'/hash',
                               fallback_file=prices.as_posix()))
    (tmp / 'config.yaml').write_text(json.dumps(config), encoding='utf8')
    env = dict(DATA_DIR=str(tmp), TEMP=str(tmp), TMP=str(tmp),
               HTTP_PROXY=upstream, HTTPS_PROXY=upstream, NO_PROXY=HOST,
               GOMAXPROCS="3", GOMEMLIMIT="1536MiB")
    if os.name == 'nt':
        env['SystemRoot'] = os.environ['SystemRoot']
    else:
        env.update(HOME=str(tmp), TMPDIR=str(tmp))
    log = stack.enter_context((tmp / 'app.log').open('wb'))
    image = None
    runtime = os.getenv('PRIVACY_RUNTIME_IMAGE')
    if runtime or os.getenv('PRIVACY_LINUX_CONTAINER') == '1':
        import linux_container
        check(sys.platform == 'linux' and not os.getenv('PRIVACY_SOAK_SECONDS')
              and not os.getenv('PRIVACY_ROLLBACK_EXE'), 'container smoke requires Linux and one build')
        image = linux_container.verify_runtime(tmp,runtime,binary) if runtime else linux_container.build(tmp, binary)

    def launch(program):
        if image:
            app = linux_container.launch(stack, tmp, image, env, prices, log, release=bool(runtime))
        else:
            app = stack.enter_context(sp.Popen([program], cwd=tmp, env=env, stdout=log, stderr=sp.STDOUT))
            stack.callback(app.terminate)
        for _ in range(100):
            check(app.poll() is None, 'server exited')
            try:
                check(request(app_port, '/health') == {'status': 'ok'}, 'bad health')
                break
            except OSError:
                time.sleep(.2)
        else:
            raise RuntimeError('health timeout')
        return app

    # A randomly generated key on every server restart strands queued
    # messages. Reject both missing and malformed keys before any migration.
    config_path = tmp/'config.yaml'
    for candidate in [None, 'invalid-synthetic-key']:
        bad = dict(config)
        bad.pop('totp')
        if candidate:
            bad['totp'] = dict(encryption_key=candidate)
        config_path.write_text(json.dumps(bad), encoding='utf8')
        if image:
            trial = linux_container.launch(stack,tmp,image,env,prices,log,release=bool(runtime))
        else:
            trial = stack.enter_context(sp.Popen([binary],cwd=tmp,env=env,stdout=log,stderr=sp.STDOUT))
        try:
            code = trial.wait(timeout=15)
        finally:
            if trial.poll() is None:
                trial.terminate()
                trial.wait(timeout=10)
        log.flush()
        recorded = (tmp/'app.log').read_bytes()
        check(code != 0 and recorded.count(b'Sub2Redact needs a fixed TOTP_ENCRYPTION_KEY') >= (2 if candidate else 1)
              and b'invalid-synthetic-key' not in recorded, 'missing or invalid key startup guard')
        check(sql("SELECT to_regclass('public.schema_migrations') IS NULL") == 't', 'unexpected setup mutation')
    print('missing and invalid encryption keys rejected before migrations')
    config_path.write_text(json.dumps(config), encoding='utf8')
    app = launch(binary)
    verify_public_build(app_port, binary)
    applied = set(sql('select filename from schema_migrations').splitlines())
    expected = {f.name for f in (BACKEND / 'migrations').glob('*.sql')}
    check(applied == expected, f'migration mismatch {applied ^ expected}')
    print(f'health 200, migrations {len(applied)}')
    key = 'sk-' + secrets.token_hex(20)
    credentials = json.dumps(dict(api_key='synthetic', base_url=upstream))
    sql(f"""BEGIN;
    INSERT INTO users(email,password_hash,balance) VALUES ('user@example.invalid','disabled',10);
    INSERT INTO groups(name,platform) VALUES ('smoke','openai');
    INSERT INTO accounts(name,platform,type,credentials,extra) VALUES
      ('echo','openai','apikey','{credentials}','{{"openai_responses_mode":"force_chat_completions"}}');
    INSERT INTO account_groups(account_id,group_id) SELECT a.id,g.id FROM accounts a,groups g
      WHERE a.name='echo' AND g.name='smoke';
    INSERT INTO api_keys(user_id,key,name,group_id) SELECT u.id,'{key}','smoke',g.id FROM users u,groups g
      WHERE u.email='user@example.invalid' AND g.name='smoke';
    COMMIT;""")
    user_id=int(sql("SELECT id FROM users WHERE email='user@example.invalid'"))
    wordfile=tmp/'scoped-words.json'
    wordfile.write_text(json.dumps([dict(user_id=user_id,words=['QuartzDawnFixture','Project Dawn',stack_programming.WORD])]),encoding='utf8')
    env['GATEWAY_PRIVACY_WORDS_FILE']=str(wordfile)
    source = os.getenv('PRIVACY_PROOF_SOURCE')
    proof_source = Path(source).resolve(strict=True) if source else None
    if proof_source:
        env['GATEWAY_PRIVACY_RECEIPT_FILE'] = str(proof_source)
    model_dir=os.getenv('ASTRLINK_TEST_DIR')
    if model_dir:
        env['GATEWAY_PRIVACY_MODEL_DIR']=str(Path(model_dir).resolve(strict=True))
    # Direct SQL fixtures bypass normal scheduler notifications. Restart the
    # isolated app after seeding to load its account snapshot before traffic.
    app.terminate()
    app.wait(timeout=10)
    app = launch(binary)
    build = verify_public_build(app_port,binary,proof_source)
    print('running binary digest verified, receipt matched:', build['receipt_match'])
    try:
        reply = request(app_port, '/v1/chat/completions', key, metadata={
            'X-Client-Request-ID': EMAIL, 'X-Request-ID': EMAIL, 'X-Codex-Turn-Metadata': EMAIL,
            'X-Codex-Installation-Id': EMAIL, 'Session_id': EMAIL, 'Conversation_id': EMAIL})
    except Exception:
        text=(tmp/'app.log').read_text(encoding='utf8',errors='replace').lower()
        flags=['connection refused','no available','no eligible','service unavailable','no healthy','no account','scheduler','missing','timeout','failed','capacity','billing','insufficient','select_account','account selection']
        print('first request diagnostics',len(echo.calls),{x:text.count(x) for x in flags if x in text})
        raise
    check(len(echo.calls) == 1, 'expected one upstream request')
    _, raw, headers = echo.calls[0]
    check(EMAIL not in json.dumps(json.loads(raw)) + headers and key not in headers, 'upstream leak')
    check(reply['choices'][0]['message']['content'] == 'Echo ' + EMAIL, 'restore failed')
    print('authenticated chat 200, upstream redacted, echo restored')
    for _ in range(20):
        usage = sql('select model,input_tokens,output_tokens from usage_logs')
        if usage:
            break
        time.sleep(.25)
    check(usage == MODEL + '|17|5', f'usage mismatch {usage}')
    print('usage', usage)
    second = 'sk-' + secrets.token_hex(20)
    sql(f"""INSERT INTO users(email,password_hash,balance) VALUES ('second@example.invalid','disabled',10);
    INSERT INTO api_keys(user_id,key,name,group_id) SELECT u.id,'{second}','second',g.id FROM users u,groups g
      WHERE u.email='second@example.invalid' AND g.name='smoke';""")
    with ThreadPoolExecutor(max_workers=2) as pool:
        def turn(i):
            addr = f'stack-smoke-{i}@outlook.com'
            result = request(app_port, '/v1/chat/completions', (key,second)[i%2],addr)
            check(result['choices'][0]['message']['content']=='Echo '+addr,'wrong user reply')
        list(pool.map(turn,range(8)))
    request(app_port, '/v1/chat/completions', key, 'API_KEY=sk-'+('Sample12'*5),403)
    check(len(echo.calls)==9, 'unexpected upstream count')
    marker='stack-smoke-'
    for _,wire,headers in echo.calls:
        check(marker not in json.dumps(json.loads(wire))+headers, 'upstream marker')
    for _ in range(25):
        stats=sql('select sum(checked),sum(masked),sum(blocked),count(distinct user_id) from privacy_daily_stats')
        if stats=='10|9|1|2': break
        time.sleep(.25)
    check(stats=='10|9|1|2',f'bad aggregate counts {stats}')
    check(sql('select count(*),sum(input_tokens),sum(output_tokens),count(distinct user_id) from usage_logs')=='9|153|45|2','usage mismatch')
    print('two users: 9 masked, 1 denied, 9 usage rows, 153 input, 45 output')
    counts = sockets = None
    tokens=verify_panel(app_port,sql)
    update_guard = os.getenv('PRIVACY_TEST_UPDATE_SHA256')
    if update_guard:
        with binary.open('rb') as f:
            check(update_guard == hashlib.file_digest(f, 'sha256').hexdigest(), 'unapproved update test binary')
        verify_update_guard(app_port, sql, binary)
    protocols = os.getenv('PRIVACY_PROTOCOL_FIXTURES') == '1'
    claude = os.getenv('PRIVACY_CLAUDE') == '1'
    exe = os.getenv('PRIVACY_CODEX_EXE')
    if claude or protocols:
        third='sk-'+secrets.token_hex(20)
        sql(f"""INSERT INTO groups(name,platform) VALUES ('claude','anthropic');
        INSERT INTO accounts(name,platform,type,credentials) VALUES ('claude','anthropic','apikey','{credentials}');
        INSERT INTO account_groups(account_id,group_id) SELECT a.id,g.id FROM accounts a,groups g WHERE a.name='claude' AND g.name='claude';
        INSERT INTO api_keys(user_id,key,name,group_id) SELECT u.id,'{third}','claude',g.id FROM users u,groups g WHERE u.email='user@example.invalid' AND g.name='claude';""")
    if claude:
        ok=claude_probe.run(tmp,echo,app_port,third)
        check(ok and len(echo.calls)==10, f'Claude loopback failed, upstream count={len(echo.calls)}')
        print('Claude Code: real gateway, SSE reply restored')
        root = tmp/'read-probe'
        root.mkdir()
        before = len(echo.calls)
        ok = claude_probe.run(root, echo, app_port, third, read=True)
        check(ok and echo.read_path is None and len(echo.calls)==before+2,
              f'Claude Read failed, upstream count={len(echo.calls)-before}')
        for _, wire, headers in echo.calls[before:]:
            check('file-contact' not in headers and 'probe@outlook.com' not in headers and
                  third not in headers and 'file-contact' not in json.dumps(json.loads(wire)),
                  'unexpected plaintext in Claude request')
        for _ in range(25):
            rows = sql("SELECT count(*) FROM usage_logs WHERE api_key_id=(SELECT id FROM api_keys WHERE name='claude')")
            if rows == '3':
                break
            time.sleep(.25)
        check(rows == '3', 'unexpected Claude usage row count')
        print('Claude Code: real Read result masked and restored, three calls billed')
        root = tmp/'edit-probe'
        root.mkdir()
        before = len(echo.calls)
        ok = claude_probe.run(root, echo, app_port, third, read=True, edit=True)
        check(ok and echo.read_path is None and echo.tool_turn == 3 and len(echo.calls)==before+4,
              f'Claude edit failed, upstream count={len(echo.calls)-before}')
        for _, wire, headers in echo.calls[before:]:
            frame = json.dumps(json.loads(wire)) + headers
            check(all(term not in frame for term in ('file-contact', 'probe@outlook.com', third)),
                  'unexpected plaintext in edit workflow')
        for _ in range(25):
            rows = sql("SELECT count(*) FROM usage_logs WHERE api_key_id=(SELECT id FROM api_keys WHERE name='claude')")
            if rows == '7':
                break
            time.sleep(.25)
        check(rows == '7', 'edit billing')
        print('Claude Code: Read, Edit, Read verified')
    if claude or protocols:
        counts = verify_count_tokens(app_port, third, echo, sql, 7 if claude else 0)
    if exe or protocols:
        fourth='sk-'+secrets.token_hex(20)
        sql(f"""INSERT INTO groups(name,platform) VALUES ('codex','openai');
        INSERT INTO accounts(name,platform,type,credentials,extra) VALUES ('codex','openai','apikey','{credentials}','{{"openai_responses_mode":"force_responses"}}');
        INSERT INTO account_groups(account_id,group_id) SELECT a.id,g.id FROM accounts a,groups g WHERE a.name='codex' AND g.name='codex';
        INSERT INTO api_keys(user_id,key,name,group_id) SELECT u.id,'{fourth}','codex',g.id FROM users u,groups g WHERE u.email='user@example.invalid' AND g.name='codex';""")
    if exe:
        before=len(echo.calls)
        ok=codex_probe.probe(Path(exe).resolve(strict=True),app_port,fourth)
        check(ok and len(echo.calls)==before+1,f'Codex gateway failed, new upstream calls={len(echo.calls)-before}')
        print('Codex: real gateway, SSE reply restored')
        before = len(echo.calls)
        echo.goal_fixture = codex_probe.GoalFixture()
        ok = codex_probe.probe(Path(exe).resolve(strict=True), app_port, fourth, goal=True)
        check(ok and echo.goal_fixture.complete and len(echo.calls)==before+2,
              f'Codex goal probe failed, new upstream calls={len(echo.calls)-before}')
        for _, wire, headers in echo.calls[before:]:
            check('probe@outlook.com' not in headers and fourth not in headers and
                  'probe@outlook.com' not in json.dumps(json.loads(wire)), 'Codex plaintext')
        for _ in range(25):
            rows = sql("SELECT count(*) FROM usage_logs WHERE api_key_id=(SELECT id FROM api_keys WHERE name='codex')")
            if rows == '3':
                break
            time.sleep(.25)
        check(rows == '3', 'unexpected Codex usage row count')
        print('Codex: get_goal round trip, three calls billed')
        del echo.goal_fixture
    if exe or protocols:
        sockets = stack_programming.verify_responses(app_port, fourth, echo, sql, EMAIL, request, check, 3 if exe else 0)
        print('Responses WebSocket verification', sockets)
    prefix = verify_prefix(app_port, key, second, echo, sql)
    programming = stack_programming.verify(app_port, second, echo, sql, MODEL, EMAIL, request, check)
    print('streamed Chat tools verified', programming)
    output_check = stack_programming.verify_output(app_port, key, echo, sql, MODEL, EMAIL, request, check)
    print('structured and error checks',output_check)
    panel, kid = verify_policies(app_port,tokens,[key,second],echo,bool(model_dir))
    verify_tool_replay(app_port,key,second,echo)
    retries = {}
    for status in (503,429):
        group = f'retry-{status}'
        retry_key = 'sk-' + secrets.token_hex(20)
        sql(f"""INSERT INTO groups(name,platform) VALUES ('{group}','openai');
        INSERT INTO accounts(name,platform,type,credentials,extra)
          SELECT '{group}-'||i,'openai','apikey',jsonb_build_object('api_key','synthetic-{group}-'||i,'base_url','{upstream}'),
            '{{"openai_responses_mode":"force_chat_completions"}}' FROM generate_series(1,2) i;
        INSERT INTO account_groups(account_id,group_id) SELECT a.id,g.id FROM accounts a,groups g WHERE a.name LIKE '{group}-%' AND g.name='{group}';
        INSERT INTO api_keys(user_id,key,name,group_id) SELECT u.id,'{retry_key}','{group}',g.id FROM users u,groups g WHERE u.email='user@example.invalid' AND g.name='{group}';""")
        before = len(echo.calls)
        echo.fail_once = status
        reply = request(app_port, '/chat/completions', retry_key, compressed=True)
        attempts = echo.calls[before:]
        check(len(attempts)==2 and reply['choices'][0]['message']['content']=='Echo '+EMAIL, 'retry reply/count')
        bodies=[json.loads(wire)['messages'][-1]['content'] for _,wire,_ in attempts]
        check(bodies[0]==bodies[1] and marker not in bodies[0] and EMAIL_MARKER.search(bodies[0]), 'retry not masked')
        for _ in range(25):
            billed=sql(f"SELECT count(*) FROM usage_logs WHERE api_key_id=(SELECT id FROM api_keys WHERE name='{group}')")
            if billed!='0': break
            time.sleep(.25)
        check(billed=='1','retry usage mismatch')
        print(status, 'retry: both attempts masked and one usage row')
        retries[status]=dict(attempts=len(attempts), usage_rows=int(billed))
    verify_metadata(app_port, key, echo)
    browser = None
    if os.getenv('PRIVACY_LIVE_UI') == '1':
        check(build['receipt_match'] and model_dir and not os.getenv('PRIVACY_ROLLBACK_EXE')
              and not os.getenv('PRIVACY_SOAK_SECONDS'), 'UI needs a paired build, model and independent fixture')
        from browser_live import verify as exercise_ui
        before = len(echo.calls)
        with binary.open('rb') as source_file:
            sha = hashlib.file_digest(source_file,'sha256').hexdigest()
        browser = exercise_ui(app_port,tokens[0],kid,sha,build['commit'],build['tested_utc'])
        state = sql(f"select mode,version from privacy_key_policy where key_id={int(kid)}")
        check(state == 'standard|6' and len(echo.calls)==before,'browser updates did not persist cleanly')
        check(browser == dict(widths=[360,1440], policy_version=6, receipt_match=True, summary_days=7,
                              writes=4, last_mode='standard'), 'incomplete live UI verification')
        browser.update(live=True,forwarded=len(echo.calls)-before)
        print('real embedded UI verified, version 6 persisted, no generation requests')
    proxy = None
    if nginx := os.getenv('PRIVACY_NGINX_EXE'):
        from stack_proxy import probe
        proxy = probe(nginx, tmp, app_port, second, MODEL, EMAIL, echo, check)
        print('proxy verified', proxy)
    rollback = None
    if previous := os.environ.get('PRIVACY_ROLLBACK_EXE'):
        check(model_dir, 'rollback rejected: enhanced policy requires ASTRLINK_TEST_DIR')
        previous = Path(previous).resolve(strict=True)
        with previous.open('rb') as f:
            prior_hash = hashlib.file_digest(f, 'sha256').hexdigest()
        with binary.open('rb') as current:
            check(prior_hash != hashlib.file_digest(current, 'sha256').hexdigest(), 'need two builds')
        before = int(sql('select count(*) from usage_logs'))
        expected_rows = before
        for stage, program in [('rollback', previous), ('return', binary)]:
            app.terminate()
            app.wait(timeout=10)
            try:
                app = launch(program)
                verify_public_build(app_port,program,proof_source if program == binary else None)
                verify_metadata(app_port,key,echo)
                expected_rows += verify_rollback_policy(app_port, panel, kid, [key, second], echo, sql)
            except Exception as exc:
                raise RuntimeError(f'{stage} rejected: enhanced policy checks failed') from exc
            for _ in range(25):
                rows = int(sql('select count(*) from usage_logs'))
                if rows >= expected_rows:
                    break
                time.sleep(.25)
            check(rows == expected_rows, f'{stage} rejected: usage mismatch')
            check(set(sql('select filename from schema_migrations').splitlines()) == applied, 'migration drift')
        rollback = dict(previous_sha256=prior_hash, returns=2, usage_delta=rows-before,
                        enhanced_version=1, scoped_words=True, metadata_checked=True, stale_write_status=409,
                        policy_db_failure_status=503, policy_db_failure_forwarded=0)
        print('rollback and return: enhanced v1 retained, scoped words, stale write 409, policy outage 503')
    soak = None
    if seconds := int(os.getenv('PRIVACY_SOAK_SECONDS', '0')):
        from stack_soak import measure
        if rollback:
            # The separate standard-mode soak sends payloads above the enhanced limit.
            check(panel(0,kid,'standard',1)['version']==2,'prepare standard soak')
        soak = measure(seconds, app, app_port, [key,second], sql, echo, request, check, redis_port, int(port),
                       pg_cid=cid if resources else None)
    log.flush()
    logs = (tmp/'app.log').read_bytes()
    dump = sp.run([DOCKER,'exec',cid,'pg_dump','--data-only','-U','postgres','postgres'],
                  capture_output=True,check=True,timeout=60).stdout
    check(logs and b'usage_logs' in dump, 'missing retention evidence')
    restored, backup = restore_fixture(cid, sql)
    needles = [marker, 'Boundary', 'file-contact@outlook.com', 'probe@outlook.com', 'Sample12'*5]
    log_parts = check_gateway_logs(tmp/'logs', needles)
    for needle in needles:
        redis.stdin.write((needle+'\n').encode())
        redis.stdin.flush()
        check(redis.stdout.readline().strip()==b'true','cache check failed')
        check(needle.encode() not in logs,'application log check failed')
        check(needle.encode() not in dump,'database check failed')
        check(needle.encode() not in restored,'restored backup check failed')
    print('backup restored', backup)
    print('synthetic markers absent from stdout/stderr, PostgreSQL data dump and',
          'Redis RDB + AOF' if real else 'miniredis DB0')



    with binary.open('rb') as executable:
        digest = hashlib.file_digest(executable, 'sha256').hexdigest()
    return dict(schema='sub2redact-stack-v1', build=build, stable_key_guard=True, browser=browser, programming=programming,
                output_check=output_check, responses_ws=sockets, application_log_parts=log_parts,
                metadata_checked=True, count_tokens=counts, compressed_retry=True, container_image=image,
                release_image=bool(runtime), backup=backup, proxy=proxy, update_guard=bool(update_guard),
                environment='isolated_synthetic',
                tested_utc=datetime.datetime.now(datetime.timezone.utc).isoformat(),
                executable_sha256=digest, migrations=len(applied),
                storage=['stdout_stderr','pg_dump',*(['redis_rdb','redis_aof'] if real else ['miniredis'])],
                initial_batch=dict(users=2,masked=9,blocked=1,usage_rows=9),
                retry=retries[503], rate_limit_retry=retries[429],
                codex_sse=bool(os.getenv('PRIVACY_CODEX_EXE')),claude_sse=os.getenv('PRIVACY_CLAUDE')=='1',
                claude_edit=os.getenv('PRIVACY_CLAUDE')=='1',codex_goal=bool(os.getenv('PRIVACY_CODEX_EXE')),claude_read=bool(os.getenv('PRIVACY_CLAUDE')=='1'),policy_checked=True,enhanced_available=bool(model_dir),redis_fsync=policy if real else None,tool_replay=True,prefix=prefix,panel_checked=True,markers_absent=True,soak=soak,rollback=rollback)


if __name__ == '__main__':
    binary = Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else ROOT.parent / 'tmp/sub2redact-rc.exe'
    with tempfile.TemporaryDirectory(prefix='sub2smoke-') as folder:
        with contextlib.ExitStack() as stack:
            receipt = run(stack, Path(folder), binary)
    print('cleanup complete')
    if filename:=os.getenv('PRIVACY_STACK_RECEIPT'):
        Path(filename).write_text(json.dumps(receipt,indent=2)+'\n',encoding='utf8',newline='\n')
