"""Run Windows Claude Code --bare against an in-process synthetic Messages endpoint.

Only prints request structure and verifies the CLI consumed a synthetic SSE reply.
Uses CLI network controls and a rejecting proxy. No OS network sandbox is applied.
"""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


MODEL = 'claude-sonnet-4-6'
PROMPT = 'Synthetic test: probe@outlook.com'
REPLY = 'local-probe-ok'
KEY = 'dummy-loopback-only'


def events(read_path=None, turn=0):
    message = dict(type='message', id='msg_test', model=MODEL, role='assistant',
                   content=[], stop_reason=None, stop_sequence=None,
                   usage=dict(input_tokens=10, output_tokens=1))
    yield dict(type='message_start', message=message)
    if read_path:
        yield dict(type='content_block_start', index=0, content_block=dict(
            type='tool_use', id=f'toolu_fixture{turn}', name='Edit' if turn == 1 else 'Read', input={}))
        arguments = {'file_path': str(read_path)}
        if turn == 1:
            arguments.update(old_string='fixture-data', new_string='updated-data')
        yield dict(type='content_block_delta', index=0, delta=dict(
            type='input_json_delta', partial_json=json.dumps(arguments)))
    else:
        yield dict(type='content_block_start', index=0, content_block=dict(type='text', text=''))
        yield dict(type='content_block_delta', index=0, delta=dict(type='text_delta', text=REPLY))
    yield dict(type='content_block_stop', index=0)
    yield dict(type='message_delta', delta=dict(stop_reason='tool_use' if read_path else 'end_turn', stop_sequence=None),
               usage=dict(output_tokens=4))
    yield dict(type='message_stop')


def shape(obj):
    if isinstance(obj, dict):
        return {k: shape(v) for k, v in obj.items()}
    if isinstance(obj, list):
        return [shape(v) for v in obj]
    if isinstance(obj, str) and obj in {
            'user', 'text', 'ephemeral', 'adaptive', 'omitted', 'summarized',
            'clear_thinking_20251015', 'all', 'low', 'medium', 'high', 'xhigh', 'max'}:
        return obj
    return type(obj).__name__


class Mock(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send_error(self, code, *args):
        self.server.rejected.set()
        super().send_error(code)

    def do_POST(self):
        size = int(self.headers.get('Content-Length', 0))
        if (self.path.partition('?')[0] != '/v1/messages' or not 0 < size <= 2**20
                or self.headers.get('x-api-key') != KEY):
            return self.send_error(400)
        body = json.loads(self.rfile.read(size))
        if body.get('stream') is not True or PROMPT not in json.dumps(body.get('messages')):
            return self.send_error(400)
        self.server.shapes.append(dict(payload=shape(body), query='beta=true' if self.path.endswith('?beta=true') else ('other' if '?' in self.path else 'none')))
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        for event in events():
            self.wfile.write(f"event: {event['type']}\ndata: {json.dumps(event)}\n\n".encode())


def run(root, server, gateway_port=None, gateway_key=None, read=False, edit=False):
    exe = shutil.which('claude.exe')
    if os.name != 'nt' or not exe:
        raise SystemExit('Requires Windows native claude.exe')
    for folder in ['home', 'config', 'work', 'temp']:
        (root / folder).mkdir()
    url = f'http://127.0.0.1:{server.server_port}'
    env = {k: os.environ[k] for k in ['SystemRoot', 'ComSpec', 'WINDIR']}
    env.update(HOME=str(root/'home'), USERPROFILE=str(root/'home'),
               CLAUDE_CONFIG_DIR=str(root/'config'), APPDATA=str(root/'home'),
               LOCALAPPDATA=str(root/'home'), TEMP=str(root/'temp'), TMP=str(root/'temp'),
               PATH=env['SystemRoot'] + r'\System32;C:\Program Files\Git\bin',
               ANTHROPIC_API_KEY=gateway_key or KEY, ANTHROPIC_BASE_URL=f'http://127.0.0.1:{gateway_port}' if gateway_port else url,
               CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC='1', DISABLE_AUTOUPDATER='1',
               DISABLE_TELEMETRY='1', DISABLE_ERROR_REPORTING='1',
               HTTP_PROXY=url, HTTPS_PROXY=url, ALL_PROXY=url, NO_PROXY='127.0.0.1')

    def invoke(*args):
        return subprocess.run([exe, *args], cwd=root/'work', env=env, timeout=30,
                              stdin=subprocess.DEVNULL, capture_output=True)

    version = re.match(rb'\d+\.\d+\.\d+', invoke('--version').stdout)
    if not version:
        raise SystemExit('Unknown CLI version')
    tools = ['--tools', '']
    if read:
        server.edit_probe = edit
        server.tool_turn = 0
        server.read_path = (root/'work'/'contact.txt').resolve()
        server.read_path.write_text('fixture-data file-contact@outlook.com', encoding='utf8')
        tools = ['--tools', 'Read', '--allowedTools', 'Read', '--max-turns', '2']
        if edit:
            tools = ['--tools', 'Read', 'Edit', '--allowedTools', 'Read', 'Edit', '--permission-mode', 'acceptEdits', '--max-turns', '4']
    result = invoke('--bare', '--no-session-persistence', '--strict-mcp-config',
                    '--setting-sources', '', *tools, '--model', MODEL, '-p', PROMPT)
    if edit and (root/'work'/'contact.txt').read_text(encoding='utf8') != 'updated-data file-contact@outlook.com':
        return False
    if gateway_port:
        return result.returncode == 0 and result.stdout.strip() == (b'file-contact@outlook.com' if read else b'probe@outlook.com')
    ok = result.returncode == 0 and result.stdout.strip() == REPLY.encode()
    rejected = server.rejected.is_set()
    print(json.dumps(dict(version=version[0].decode(), requests=server.shapes,
                          reply_ok=ok, unexpected_request=rejected)))
    return 0 if ok and not rejected and len(server.shapes) == 1 else 1


if __name__ == '__main__':
    with tempfile.TemporaryDirectory() as tmp, ThreadingHTTPServer(('127.0.0.1', 0), Mock) as srv:
        srv.shapes = []
        srv.rejected = threading.Event()
        threading.Thread(target=srv.serve_forever, daemon=True).start()
        try:
            raise SystemExit(run(Path(tmp), srv))
        finally:
            srv.shutdown()
