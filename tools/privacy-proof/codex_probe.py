"""Inspect the first local Codex request. Run python -I codex_probe.py PATH_TO_CODEX_EXE.

Only the pinned native CLI is accepted. No CLI logs, header values, prompts,
identifiers or user config are copied to the report. The mock terminates the
request with HTTP 400 before any model response or tool execution. The separate
stack harness uses a loopback gateway and a fixed get_goal tool fixture.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer


def shape(value, key=""):
    if isinstance(value, dict):
        return {k: shape(v, k) for k, v in value.items() if re.fullmatch(r"[a-zA-Z0-9_.-]{1,80}", k)}
    if isinstance(value, list):
        return [shape(v, key) for v in value]
    if key in {"role", "type", "effort", "verbosity", "summary", "tool_choice", "include"} and value in {
        "developer", "user", "assistant", "system", "message", "input_text", "output_text",
        "custom", "function", "namespace", "web_search", "tool_search", "object", "string", "number",
        "integer", "boolean", "array", "null", "low", "high", "medium", "auto", "reasoning.encrypted_content",
    }:
        return value
    if isinstance(value, str):
        return "<text>"
    return value if isinstance(value, bool) or value is None else "<number>"


class Mock(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_CONNECT(self):
        self.server.blocked += 1
        self.send_error(403)

    def do_POST(self):
        size = int(self.headers.get('Content-Length', 0))
        if self.path == '/v1/responses' and 0 < size <= 2**21 and not self.server.report:
            body = json.loads(self.rfile.read(size))
            self.server.report = shape(body)
        self.send_error(400)


class GoalFixture:
    """Two Responses turns with only the client's read-only get_goal tool."""
    def __init__(self):
        self.marker = None
        self.complete = False

    def respond(self, handler, raw):
        body = json.loads(raw)
        items = body['input']
        users = [x for x in items if x.get('role') == 'user']
        tokens = re.findall(r'\{\{EMAIL_[a-z2-7]{8}\}\}', json.dumps(users))
        if (not tokens or self.complete or
                'probe@outlook.com' in json.dumps(body) + str(handler.headers)):
            return handler.send_error(422)
        first = self.marker is None
        if first:
            if not any(t.get('name') == 'get_goal' for t in body['tools']):
                return handler.send_error(422)
            self.marker = tokens[-1]
        call_id = 'call_codex_fixture'
        arguments = {}
        if not first:
            calls = [x for x in items if x.get('type') == 'function_call']
            results = [x for x in items if x.get('type') == 'function_call_output']
            if (len(calls) != 1 or len(results) != 1 or calls[0].get('name') != 'get_goal'
                    or calls[0].get('call_id') != call_id or results[0].get('call_id') != call_id
                    or json.loads(calls[0]['arguments']) != arguments
                    or json.loads(results[0]['output']) != dict(goal=None, remainingTokens=None, completionBudgetReport=None)
                    or 'id' in calls[0] or 'id' in results[0] or self.marker not in tokens):
                return handler.send_error(422)

        def emit(kind, **fields):
            data = json.dumps(dict(type='response.' + kind, **fields))
            handler.wfile.write(f'data: {data}\n\n'.encode())

        handler.send_response(200)
        handler.send_header('Content-Type', 'text/event-stream')
        handler.end_headers()
        response = dict(id='resp_goal' if first else 'resp_done', object='response',
                        status='in_progress', output=[])
        emit('created', response=response)
        if first:
            item = dict(id='fc_fixture', type='function_call', name='get_goal',
                        call_id=call_id, arguments='', status='in_progress')
            emit('output_item.added', output_index=0, item=item)
            item.update(arguments=json.dumps(arguments), status='completed')
            emit('function_call_arguments.delta', item_id=item['id'], output_index=0, delta=item['arguments'])
            emit('function_call_arguments.done', item_id=item['id'], output_index=0, arguments=item['arguments'])
        else:
            item = dict(id='msg_done', type='message', role='assistant', content=[])
            emit('output_item.added', output_index=0, item=item)
            emit('output_text.delta', item_id=item['id'], output_index=0, content_index=0, delta=self.marker)
            item['content'] = [dict(type='output_text', text=self.marker, annotations=[])]
            self.complete = True
        emit('output_item.done', output_index=0, item=item)
        response.update(output=[item], status='completed', usage=dict(input_tokens=12, output_tokens=3, total_tokens=15))
        emit('completed', response=response)


def probe(binary, gateway_port=None, gateway_key=None, goal=False):
    with tempfile.TemporaryDirectory() as temp, HTTPServer(('127.0.0.1', 0), Mock) as mock:
        mock.report = {}
        mock.blocked = 0
        url = f'http://127.0.0.1:{mock.server_port}'
        home = Path(temp)
        work = home / 'work'
        work.mkdir()
        env = {k: temp for k in ('HOME', 'USERPROFILE', 'APPDATA', 'LOCALAPPDATA', 'CODEX_HOME', 'TMP', 'TEMP', 'XDG_CONFIG_HOME')}
        env.update(SystemRoot=os.environ['SystemRoot'], PATH=str(home), NO_PROXY='127.0.0.1',
                   HTTPS_PROXY=url, HTTP_PROXY=url, ALL_PROXY=url, OPENAI_BASE_URL=url+'/v1',
                   GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL=os.devnull)
        opts = dict(env=env, cwd=work, stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=20)
        version = subprocess.check_output([binary, '--version'], **opts).strip()
        if version != b'codex-cli 0.172.0':
            raise SystemExit('Unverified CLI version')
        args = [binary, 'exec', '--ephemeral', '--ignore-user-config', '--ignore-rules',
                '--skip-git-repo-check', '--sandbox', 'read-only', '-m', 'gpt-5.4']
        config = {
            'model_provider': 'localprobe', 'model_providers.localprobe.name': 'probe',
            'model_providers.localprobe.base_url': url + '/v1',
            'model_providers.localprobe.wire_api': 'responses',
            'model_providers.localprobe.requires_openai_auth': False,
            'model_providers.localprobe.request_max_retries': 0,
            'model_providers.localprobe.stream_max_retries': 0,
            'cli_auth_credentials_store': 'file', 'check_for_update_on_startup': False,
            'analytics.enabled': False, 'feedback.enabled': False, 'web_search': 'disabled',
            'chatgpt_base_url': url, 'project_doc_max_bytes': 0,
        }
        if gateway_port:
            env['LOCAL_PROBE_KEY'] = gateway_key
            config['model_providers.localprobe.env_key'] = 'LOCAL_PROBE_KEY'
            config['model_providers.localprobe.base_url'] = f'http://127.0.0.1:{gateway_port}/v1'
        for key, val in config.items():
            args.extend(['-c', f'{key}={json.dumps(val)}'])
        if goal:
            # get_goal requires a session store. CODEX_HOME is an empty temporary
            # directory that is deleted after this isolated invocation.
            args.remove('--ephemeral')
        args.append('Inspect the goal of this synthetic fixture. Email: probe@outlook.com' if goal else
                    'Reply OK to this synthetic fixture. No tools. Email: probe@outlook.com')
        thread = threading.Thread(target=mock.serve_forever, daemon=True)
        thread.start()
        try:
            result = subprocess.run(args, stdout=subprocess.PIPE, **opts)
        finally:
            mock.shutdown()
            thread.join()
        if gateway_port:
            return result.returncode == 0 and b'probe@outlook.com' in result.stdout
        if not mock.report:
            raise SystemExit('No loopback Responses POST observed')
        print(json.dumps(dict(version=version.decode(), blocked=mock.blocked, shape=mock.report)))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('binary', type=Path)
    exe = parser.parse_args().binary.resolve(strict=True)
    if exe.name.lower() != 'codex.exe':
        parser.error('Pass the native codex.exe directly')
    probe(exe)
