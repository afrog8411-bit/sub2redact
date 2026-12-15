"""Loopback-only Nginx fixture. No production configuration or shared log files."""
import contextlib
import hashlib
import http.client
import json
from pathlib import Path
import re
import socket
import subprocess
import time


DIGEST = '6ce830d8121ac1bdf95b6748e0155bbf7ed48ad8fc1ec33c9e9d102b3d0cfc21'


def probe(program, tmp, port, key, model, email, echo, check):
    with socket.socket() as offline:
        offline.bind(('127.0.0.1', 0))
        return _run(program, tmp, port, key, model, email, echo, check, offline.getsockname()[1])


def _run(program, tmp, port, key, model, email, echo, check, offline):
    exe = Path(program).resolve(strict=True)
    check(hashlib.sha256(exe.read_bytes()).hexdigest() == DIGEST, 'unexpected nginx executable')
    root = tmp/'nginx'
    (root/'logs').mkdir(parents=True)
    (root/'temp').mkdir()
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        listen = sock.getsockname()[1]
    config = Path(__file__).with_name('nginx-fixture.conf').read_text(encoding='ascii')
    (root/'probe.conf').write_text(config.replace('@LISTEN@',str(listen)).replace('@PORT@',str(port)).replace('@OFFLINE@',str(offline)),encoding='ascii')
    secret = 'API_KEY=sk-'+'Sample12'*5
    expected = [200,403,422,404,400,400,502]
    before = len(echo.calls)
    with (root/'stderr.log').open('wb') as err, subprocess.Popen(
            [exe, '-p', './', '-c', 'probe.conf'], cwd=root, stderr=err, stdout=err,
            creationflags=subprocess.CREATE_NO_WINDOW) as proc:
        try:
            for _ in range(60):
                check(proc.poll() is None, 'nginx startup failed')
                try:
                    with socket.create_connection(('127.0.0.1', listen),timeout=.3):
                        break
                except OSError:
                    time.sleep(.1)
            else:
                raise RuntimeError('nginx not listening')
            for i, status in enumerate(expected):
                path = '/v1/chat/completions' if i < 3 else '/missing?note='+email
                if i == 4:
                    path = '/fixture-outage?note='+email
                if i == 5:
                    path = '/v1/chat/completions?note='+email
                if i == 6:
                    path = '/fixture-outage'
                payload = dict(model=model,messages=[dict(role='user',content=secret if i==1 else email)])
                if i == 2:
                    payload['unknown_fixture'] = email
                with contextlib.closing(http.client.HTTPConnection('127.0.0.1',listen,timeout=10)) as conn:
                    conn.request('POST',path,json.dumps(payload),{'Content-Type':'application/json',
                                 'Authorization':'Bearer '+key,'User-Agent':email})
                    response = conn.getresponse()
                    content = response.read()
                    check(response.status == status, f'proxy expected {status}, got {response.status}')
                    if status == 200:
                        check(json.loads(content)['choices'][0]['message']['content']==email,'proxy restore')
            check(len(echo.calls)==before+1,'proxy unexpected forwarding')
            _, wire, headers = echo.calls[-1]
            check(email not in json.dumps(json.loads(wire))+headers and key not in headers,'proxy egress')
        finally:
            if proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=5)
    lines = (root/'logs/access.log').read_text().splitlines()
    check(len(lines)==len(expected) and all(re.fullmatch(fr'POST {code} [0-9.]+',line)
          for code,line in zip(expected,lines)),'proxy access log format')
    errors = (root/'logs/error.log').read_bytes()
    check(b'notice' in errors,'missing proxy startup evidence')
    check(b'/fixture-outage' in errors and b'upstream' in errors,'missing real upstream failure')
    check(email.encode() not in errors, 'query marker retained in nginx error log')
    for file in root.rglob('*'):
        if file.is_file():
            raw = file.read_bytes()
            check(all(v.encode() not in raw for v in (email,key,secret[8:])), 'proxy retention')
    return dict(version='1.28.2', statuses=expected, forwarded=1, access_rows=len(lines),
                error_log_checked=True, outage_logged=True, markers_absent=True)
