"""Chat protocol fixtures only. No external editor, network or tool execution."""
import contextlib
import http.client
import json
import re
import time


WORD = 'Project "Dawn"\\code\nBoundary'


def respond(handler, wire, model, email):
    body = json.loads(wire)
    first = body['messages'][0]['content']
    if first == 'Return a structured contact.':
        spec = body['response_format']['json_schema']['schema']
        tag = body['messages'][1]['content']
        if (not re.fullmatch(r'\{\{TERM_[a-z2-7]{8}\}\}',tag) or
                list(spec['properties']) != ['title', 'description'] or
                spec['properties']['title']['description'] != tag):
            handler.send_error(422)
            return True
        inner = json.dumps(dict(title=tag,description='unchanged'))
        data = dict(id='chatcmpl-structured', object='chat.completion', model=model,
                    choices=[dict(index=0,finish_reason='stop',message=dict(role='assistant',content=inner))],
                    usage=dict(prompt_tokens=17,completion_tokens=5,total_tokens=22))
        handler.send_response(200)
        handler.send_header('Content-Type','application/json')
        handler.end_headers()
        handler.wfile.write(json.dumps(data).encode())
        return True
    if first == 'Simulated stream error.':
        handler.send_response(200)
        handler.send_header('Content-Type','text/event-stream')
        handler.end_headers()
        for frame in [dict(choices=[dict(index=0,delta=dict(content='partial'))]),
                      dict(choices=[],usage=dict(prompt_tokens=17,completion_tokens=5,total_tokens=22)),
                      dict(error=dict(type='server_error',message='stack-smoke-stream-provider@example.invalid'))]:
            handler.wfile.write(('data: '+json.dumps(frame)+'\n\n').encode())
        handler.wfile.write(b'data: [DONE]\n\n')
        return True
    if first != 'Review the synthetic patch.':
        return False
    turns = body['messages']
    token = turns[1]['content']
    if (not re.fullmatch(r'\{\{EMAIL_[a-z2-7]{8}\}\}', token) or email in json.dumps(body)
            or not body['stream_options']['include_usage']):
        handler.send_error(422)
        return True
    handler.send_response(200)
    handler.send_header('Content-Type', 'text/event-stream')
    handler.end_headers()

    def emit(choices, **extra):
        frame = dict(id='chatcmpl-synthetic-edit', object='chat.completion.chunk', created=123456789,
                     model=model, choices=choices, **extra)
        handler.wfile.write(('data: ' + json.dumps(frame) + '\n\n').encode())
        handler.wfile.flush()

    def delta(finish_reason=None, **values):
        emit([dict(index=0, delta=values, finish_reason=finish_reason)])

    delta(role='assistant')
    if len(turns) == 2:
        for i in (0, 1):
            delta(tool_calls=[dict(index=i, id='call_'+str(i), type='function',
                                   function=dict(name='lookup', arguments='{"contact":"'+token[:9]))])
        for i in (1, 0):
            delta(tool_calls=[dict(index=i, function=dict(arguments=token[9:]+'"}'))])
        delta('tool_calls')
    else:
        delta(content='Reply '+token[:10])
        delta(content=token[10:])
        delta('stop')
    emit([], usage=dict(prompt_tokens=17, completion_tokens=5, total_tokens=22))
    handler.wfile.write(b'data: [DONE]\n\n')
    return True


def verify(port, key, echo, sql, model, email, request, check):
    turns = [dict(role='developer', content='Review the synthetic patch.'),dict(role='user',content=email)]
    function = dict(name='lookup',parameters=dict(type='object',properties={'contact':dict(type='string')},
                                                  required=['contact'],additionalProperties=False))
    body = dict(model=model, messages=turns, stream=True, stream_options=dict(include_usage=True),
                tools=[dict(type='function',function=function)], tool_choice='auto', parallel_tool_calls=True)
    paths = ['/chat/completions', '/v1/chat/completions']
    before = len(echo.calls)
    query = "SELECT count(*),sum(input_tokens),sum(output_tokens) FROM usage_logs WHERE api_key_id=(SELECT id FROM api_keys WHERE name='second')"
    start = [int(n) for n in sql(query).split('|')]
    for path in paths:
        for invalid in (dict(model=model,input=email), dict(body, input=email),
                        dict(body, reasoning=dict(effort='medium')),dict(body, tools=[dict(type='function',**function)])):
            request(port,path,key,expected=422,payload=invalid)
    check(len(echo.calls)==before,'mixed Chat and Responses payload forwarded')

    def send(path):
        index = len(echo.calls)
        with contextlib.closing(http.client.HTTPConnection('127.0.0.1',port,timeout=10)) as conn:
            conn.request('POST', path,json.dumps(body),{'Content-Type':'application/json','Authorization':'Bearer '+key})
            reply = conn.getresponse()
            data = reply.read().decode()
            check(reply.status==200 and reply.getheader('Content-Type','').startswith('text/event-stream'),
                  f'Chat stream HTTP {reply.status}')
        check(len(echo.calls)==index+1,'Chat stream forwarding count')
        _, raw, headers = echo.calls[-1]
        check(email not in json.dumps(json.loads(raw))+headers and key not in headers,'Chat stream egress')
        frames = [line[5:].strip() for line in data.splitlines() if line.startswith('data:')]
        check(frames and frames[-1]=='[DONE]','missing Chat terminal')
        events = [json.loads(line) for line in frames[:-1]]
        check(events[-1]['choices']==[] and events[-1]['usage']==dict(
            prompt_tokens=17,completion_tokens=5,total_tokens=22),'streamed usage mismatch')
        return json.loads(raw),[event['choices'][0] for event in events[:-1]]

    first, events = send(paths[0])
    tag = first['messages'][1]['content']
    check(events[-1]['finish_reason']=='tool_calls','missing calls')
    calls = {}
    for event in events:
        for part in event['delta'].get('tool_calls', []):
            idx = part.pop('index')
            if idx not in calls:
                calls[idx] = part
            else:
                calls[idx]['function']['arguments'] += part['function']['arguments']
    check(sorted(calls)==[0,1],'expected two interleaved calls')
    for i, call in calls.items():
        check(call['id']=='call_'+str(i) and call['function']['name']=='lookup' and
              json.loads(call['function']['arguments'])==dict(contact=tag), 'tool argument modified')
    turns.append(dict(role='assistant',content=None,tool_calls=[calls[0],calls[1]]))
    turns.extend(dict(role='tool',tool_call_id=call['id'],content='Lookup '+email) for call in calls.values())
    second, events = send(paths[1])
    check(second['messages'][-1]['content']=='Lookup '+tag and second['messages'][-2]['content']=='Lookup '+tag,
          'tool results missing or unmasked')
    check(events[-1]['finish_reason']=='stop' and
          ''.join(event['delta'].get('content','') for event in events)=='Reply '+email, 'Chat delta restoration')
    for _ in range(25):
        end = [int(n) for n in sql(query).split('|')]
        if end[0] >= start[0]+2:
            break
        time.sleep(.25)
    check([a-b for a,b in zip(end,start)] == [2,34,10], 'incorrect Chat stream billing')
    return dict(interleaved_tools=2, turns=2, usage_rows=2, mismatched_denied=8, restored=True)


def verify_responses(port, key, echo, sql, email, request, check, baseline):
    """Synthetic full-history turns through the actual WebSocket adapter."""
    from websockets.sync.client import connect

    expected = baseline  # desktop CLI workflow or a new protocol-only account
    paths = ['/v1/responses','/responses','/backend-api/codex/responses']
    headers = {'Authorization':'Bearer '+key, 'X-Codex-Turn-Metadata':email}
    before = len(echo.calls)
    for path in paths:
        # A custom provider uses the local count fallback; it must not dispatch generation.
        probe = dict(model='gpt-5.4',input=email)
        count = request(port, path+'/input_tokens', key, payload=probe, compressed=True)
        check(type(count.get('input_tokens')) is int and count['input_tokens'] > 0,
              'missing local input token count')
        request(port, path+'/input_tokens', key, expected=422, payload=dict(probe,previous_response_id='private'))
        request(port, path+'/input_tokens', key, expected=403, payload=dict(probe,input='API_KEY=sk-'+'Sample12'*5))
    check(len(echo.calls)==before, 'local count sent a request')
    for path in paths:
        with connect(f'ws://127.0.0.1:{port}'+path, proxy=None, compression=None, open_timeout=10,
                     close_timeout=5, additional_headers=headers) as sock:
            def send(payload):
                sock.send(json.dumps(dict(type='response.create', model='gpt-5.4', **payload)))
            for payload, status in [(dict(input=email, previous_response_id='unknown'),422),
                                    (dict(input='API_KEY=sk-'+'Sample12'*5),403)]:
                send(payload)
                rejected = json.loads(sock.recv(timeout=10))
                check(rejected.get('type')=='error' and rejected.get('status')==status, 'WebSocket rejection')
            turns = []
            for i in range(2):
                addr = 'stack-smoke-socket-'+str(i)+'@outlook.com'
                turns.append(dict(role='user',content=addr))
                send(dict(input=turns))
                text = ''
                for _ in range(16):
                    event = json.loads(sock.recv(timeout=10))
                    check(event['type']!='error', 'unexpected WebSocket failure')
                    if event['type']=='response.output_text.delta':
                        text += event['delta']
                    if event['type']=='response.completed':
                        check(event['response']['output'][0]['content'][0]['text']==addr,
                              'WebSocket final response mismatch')
                        break
                else:
                    raise RuntimeError('WebSocket completion missing')
                check(text==addr,'WebSocket delta mismatch')
                turns.append(dict(role='assistant',content=text))
                expected += 1
                check(len(echo.calls)-before==expected-baseline,'unexpected WebSocket upstream count')
                _,wire,wire_headers = echo.calls[-1]
                check('stack-smoke-' not in json.dumps(json.loads(wire))+wire_headers and key not in wire_headers,
                      'WebSocket disclosure')
    for _ in range(25):
        rows = sql("SELECT count(*) FROM usage_logs WHERE api_key_id=(SELECT id FROM api_keys WHERE name='codex')")
        if int(rows) >= expected:
            break
        time.sleep(.25)
    check(int(rows)==expected,'WebSocket usage mismatch')
    return dict(aliases=len(paths),successful_turns=expected-baseline,denied=6,local_counts=3,
                denied_counts=6,usage_delta=int(rows)-baseline)

def verify_output(port, key, echo, sql, model, email, request, check):
    path = '/v1/chat/completions'
    query = "SELECT count(*) FROM usage_logs WHERE api_key_id=(SELECT id FROM api_keys WHERE name='smoke')"
    count = int(sql(query))
    before = len(echo.calls)
    schema = dict(type='object',properties=dict(title=dict(type='string',description=WORD),
                                                description=dict(type='string')),
                  required=['title','description'],additionalProperties=False)
    spec = dict(type='json_schema',json_schema=dict(name='report',strict=True,schema=schema))
    messages = [dict(role='developer',content='Return a structured contact.'),dict(role='user',content=WORD)]
    result = request(port,path,key,payload=dict(model=model,messages=messages,response_format=spec))
    output = json.loads(result['choices'][0]['message']['content'])
    check(output==dict(title=WORD,description='unchanged'),'embedded JSON restoration')
    schema['properties']['title']['enum'] = [email]
    request(port,path,key,expected=403,payload=dict(model=model,messages=messages,response_format=spec))
    check(len(echo.calls)==before+1,'unsafe schema forwarded')
    body = dict(model=model,stream=True,stream_options=dict(include_usage=True),
                messages=[dict(role='developer',content='Simulated stream error.'),dict(role='user',content=email)])
    with contextlib.closing(http.client.HTTPConnection('127.0.0.1',port,timeout=10)) as client:
        client.request('POST',path,json.dumps(body),{'Content-Type':'application/json','Authorization':'Bearer '+key})
        response = client.getresponse()
        wire = response.read().decode()
        check(response.status==200 and wire.count('partial')==1 and 'stack-smoke-' not in wire
              and 'upstream_error' in wire,'stream failure not sanitized')
    check(len(echo.calls)==before+2,'unexpected stream retry')
    for _, raw, headers in echo.calls[before:]:
        text = json.dumps(json.loads(raw)) + headers
        check('Boundary' not in text and email not in text and key not in headers, 'output egress')
    for _ in range(25):
        rows = int(sql(query))
        if rows>=count+2:
            break
        time.sleep(.25)
    check(rows==count+2,'stream failure or structured reply billing mismatch')
    return dict(structured=True, blocked_enum=True, error_sanitized=True, usage_delta=rows-count)
