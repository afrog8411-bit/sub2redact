"""Windows only: python -B tools/privacy-proof/windows_setup_check.py EXE [FUNCTIONAL_RECEIPT]."""
import argparse
from contextlib import closing, contextmanager, ExitStack
from datetime import datetime, timezone
import hashlib
from http.client import HTTPConnection, HTTPException
import json
import os
from pathlib import Path
from queue import Queue
import re
import secrets
import shutil
import socket
import subprocess as sp
import tempfile
from threading import Thread
import time
from unittest.mock import patch

import yaml
from playwright.sync_api import expect, sync_playwright
from browser_engine import browser_label, browser_options, start_browser

from stack_smoke import HOST, ROOT, docker, verify_public_build, wait_postgres


class CheckFailed(Exception):
    """Only constant stage names may be reported. Never include child output or HTTP bodies."""


@contextmanager
def stage(name):
    try:
        yield
    except CheckFailed:
        raise
    except Exception:
        raise CheckFailed(name) from None


def require(ok):
    if not ok:
        raise ValueError()


def sha256(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


@contextmanager
def postgres():
    password = secrets.token_hex(24)
    label = 'sub2redact.windows-setup=' + secrets.token_hex(24)

    def owned():
        return docker('ps', '-aq', '--no-trunc', '--filter', 'label=' + label).splitlines()

    require(not owned())
    cid = None
    try:
        cid = docker('create', '--pull=never', '--label', label, '--tmpfs',
                     '/var/lib/postgresql/data:rw,size=256m', '-p', '127.0.0.1::5432',
                     '-e', 'POSTGRES_PASSWORD=' + password, 'pgvector/pgvector:pg16')
        require(re.fullmatch('[0-9a-f]{64}', cid) and owned() == [cid])
        docker('start', cid)
        host, port = docker('port', cid, '5432/tcp').split(':')
        require(host == HOST and 0 < int(port) <= 65535)
        wait_postgres(cid)
        yield dict(host=HOST, port=int(port), user='postgres', password=password, dbname='postgres', sslmode='disable')
    finally:
        with stage('postgres cleanup'):
            # A timed-out create may have succeeded without returning its ID.
            ids = owned()
            if ids:
                require(len(ids) == 1 and re.fullmatch('[0-9a-f]{64}', ids[0]) and cid in (None, ids[0]))
                docker('rm', '-fv', ids[0])
                require(not owned())


@contextmanager
def redis_server(distro, executable):
    cmd = ['wsl.exe', '-d', distro, '--exec', 'python3', '-I', '-B',
           'tools/privacy-proof/stack_real_redis.py', executable, 'everysec']
    process = sp.Popen(cmd, cwd=ROOT, stdin=sp.PIPE, stdout=sp.PIPE, stderr=sp.DEVNULL,
                       creationflags=sp.CREATE_NO_WINDOW)
    try:
        ready = Queue()
        Thread(target=lambda: ready.put(process.stdout.readline()), daemon=True).start()
        port = int(ready.get(timeout=35))
        require(0 < port <= 65535 and process.poll() is None)
        yield dict(host=HOST, port=port, username='', password='', db=0, enable_tls=False)
    finally:
        with stage('redis cleanup'):
            # EOF lets the WSL helper stop only its own Redis and release its temporary directory.
            process.stdin.close()
            try:
                require(process.wait(timeout=25) == 0)
            except sp.TimeoutExpired:
                process.kill()
                process.wait(timeout=10)
                raise
            finally:
                process.stdout.close()


def request(port, path, payload=None, token=None):
    headers = {'Content-Type': 'application/json'}
    if token:
        headers['Authorization'] = 'Bearer ' + token
    with closing(HTTPConnection(HOST, port, timeout=5)) as client:
        client.request('GET' if payload is None else 'POST', path,
                       None if payload is None else json.dumps(payload), headers)
        response = client.getresponse()
        body = response.read()
        return response.status, json.loads(body) if response.status == 200 else None


def wait_ready(process, port, *, wizard):
    deadline = time.monotonic() + 75
    while time.monotonic() < deadline:
        require(process.poll() is None)
        try:
            status, body = request(port, '/setup/status')
            if status == 200 and body['code'] == 0 and body['data']['needs_setup'] is wizard:
                if wizard and body['data']['step'] == 'welcome':
                    return
                if not wizard and body['data']['step'] == 'completed' and request(port, '/health') == (200, {'status': 'ok'}):
                    return
        except (OSError, HTTPException):
            pass
        time.sleep(.25)
    raise TimeoutError()


def listener(process, port, binary, env):
    # Only the launched PowerShell's own verified binary may serve this port.
    probe = """
    $ErrorActionPreference = 'Stop'
    $s = @(Get-NetTCPConnection -State Listen -LocalPort ([int]$env:CHECK_PORT))
    if ($s.Count -ne 1 -or $s[0].LocalAddress -ne '127.0.0.1') { exit 1 }
    $child = Get-CimInstance Win32_Process -Filter ("ProcessId=" + $s[0].OwningProcess)
    if ($child.ParentProcessId -ne [int]$env:CHECK_PARENT -or $child.ExecutablePath -ne $env:CHECK_BINARY) { exit 2 }
    """
    require(process.poll() is None)
    sp.run(['pwsh.exe', '-NoProfile', '-NonInteractive', '-Command', probe],
           env=dict(env, CHECK_PORT=str(port), CHECK_PARENT=str(process.pid), CHECK_BINARY=str(binary)),
           check=True, capture_output=True, timeout=30, creationflags=sp.CREATE_NO_WINDOW)


@contextmanager
def launch(package, work, data, port, env):
    cmd = ['pwsh.exe', '-NoProfile', '-NonInteractive', '-File', str(package / 'start-sub2redact.ps1'),
           '-DataDir', str(data), '-Port', str(port)]
    process = sp.Popen(cmd, cwd=work, env=env, stdin=sp.DEVNULL, stdout=sp.DEVNULL, stderr=sp.DEVNULL,
                       creationflags=sp.CREATE_NO_WINDOW)
    try:
        yield process
    finally:
        with stage('launcher cleanup'):
            if process.poll() is None:
                sp.run([str(Path(env['SYSTEMROOT']) / 'System32/taskkill.exe'), '/PID', str(process.pid), '/T', '/F'],
                       capture_output=True, check=True, timeout=20, creationflags=sp.CREATE_NO_WINDOW)
            process.wait(timeout=10)
            with socket.socket() as probe:
                probe.settimeout(2)
                require(probe.connect_ex((HOST, port)) != 0)


def submit(page, origin, label, path):
    with page.expect_response(origin + path, timeout=60000) as result:
        page.get_by_role('button', name=label, exact=True).click()
    response = result.value
    require(response.request.method == 'POST' and response.status == 200)
    body = response.json()
    require(body['code'] == 0)
    return response.request.post_data_json, body['data']


def wizard(page, origin, database, redis, admin, port):
    with stage('database UI'):
        page.goto(origin + '/setup')
        page.get_by_placeholder('localhost', exact=True).fill(HOST)
        page.get_by_placeholder('5432', exact=True).fill(str(database['port']))
        page.get_by_placeholder('postgres', exact=True).fill(database['user'])
        page.get_by_placeholder('sub2api', exact=True).fill(database['dbname'])
        page.locator('input[type=password]').fill(database['password'])
        require(submit(page, origin, '测试连接', '/setup/test-db')[0] == database)
        page.get_by_role('button', name='下一步', exact=True).click()
    with stage('redis UI'):
        page.get_by_placeholder('6379', exact=True).fill(str(redis['port']))
        page.get_by_placeholder('localhost', exact=True).fill(HOST)
        require(submit(page, origin, '测试连接', '/setup/test-redis')[0] == redis)
        page.get_by_role('button', name='下一步', exact=True).click()
    with stage('administrator UI'):
        page.locator('input[type=email]').fill(admin['email'])
        page.locator('input[type=password]').first.fill(admin['password'])
        page.locator('input[type=password]').last.fill(admin['password'])
        page.get_by_role('button', name='下一步', exact=True).click()
    with stage('install UI'):
        payload, result = submit(page, origin, '完成安装', '/setup/install')
        require(payload['database'] == database and payload['redis'] == redis and payload['admin'] == admin)
        require(payload['server']['port'] == port and result['restart'] is True)
    with stage('automatic login redirect'):
        expect(page).to_have_url(origin + '/login', timeout=80000)
        expect(page.locator('#email')).to_be_visible()
    return payload


def login(page, origin, port, admin):
    page.locator('#email').fill(admin['email'])
    page.locator('#password').fill(admin['password'])
    with page.expect_response(origin + '/api/v1/auth/login') as pending:
        page.locator('form button[type=submit]').click()
    response = pending.value
    require(response.status == 200 and response.request.post_data_json == admin)
    token = response.json()['data']['access_token']
    page.wait_for_url(re.compile(re.escape(origin) + r'/(?:admin/)?dashboard(?:[?#].*)?$'))
    status, body = request(port, '/api/v1/auth/me', token=token)
    require(status == 200 and body['code'] == 0 and body['data']['role'] == 'admin' and body['data']['email'] == admin['email'])


def snapshot(data, admin):
    config, lock = data / 'config.yaml', data / '.installed'
    raw = config.read_bytes()
    contents = yaml.safe_load(raw)
    key = contents['totp']['encryption_key']
    require(re.fullmatch('[0-9a-f]{64}', key) and key != contents['jwt']['secret'] and int(key, 16) > 0)
    require(all(value.encode() not in raw for value in admin.values()))
    require(re.fullmatch(rb'installed_at=[0-9T:Z-]+\r?\n', lock.read_bytes()))
    return [(sha256(path), path.stat().st_mtime_ns) for path in (config, lock)]


def run(exe, source):
    options = browser_options()
    with stage('package'), tempfile.TemporaryDirectory(prefix='sub2redact-setup-') as directory:
        tmp = Path(directory)
        package, work, data = tmp / 'package', tmp / 'work', tmp / 'data'
        binary = package / 'sub2redact.exe'
        receipt = package / 'tools/privacy-proof/rc10-verified.json'
        receipt.parent.mkdir(parents=True)
        work.mkdir()
        shutil.copyfile(exe, binary)
        shutil.copytree(ROOT / 'backend/resources', package / 'resources')
        shutil.copyfile(source, receipt)
        shutil.copyfile(ROOT / 'deploy/start-sub2redact.ps1', package / 'start-sub2redact.ps1')
        record = json.loads(receipt.read_bytes())
        digest = sha256(binary)
        require(record['environment'] == 'isolated_synthetic' and record['soak'] is None and
                record['executable_sha256'] == digest and record['build']['binary_checked'] is True)
        with stage('prerequisites'):
            require(os.name == 'nt' and shutil.which('pwsh.exe') and shutil.which('docker.cmd'))
            distro = os.getenv('PRIVACY_WSL_DISTRO', 'AssetPiValidation')
            redis_binary = os.environ['PRIVACY_REDIS_SERVER']
            require(redis_binary.startswith('/') and redis_binary.endswith('/redis-server'))
        safe = {key: os.environ[key] for key in (
            'SYSTEMROOT', 'WINDIR', 'PATH', 'PATHEXT', 'COMSPEC', 'SYSTEMDRIVE', 'PROGRAMFILES',
            'PROGRAMFILES(X86)', 'PROGRAMDATA', 'USERPROFILE', 'APPDATA', 'LOCALAPPDATA') if key in os.environ}
        safe.update(TEMP=str(work), TMP=str(work))
        with patch.dict(os.environ, safe, clear=True), ExitStack() as stack:
            with stage('postgres start'):
                database = stack.enter_context(postgres())
            with stage('redis start'):
                redis = stack.enter_context(redis_server(distro, redis_binary))
            # Reserve an unused local port without listening. All external HTTP attempts fail closed.
            denied = stack.enter_context(socket.socket())
            denied.bind((HOST, 0))
            proxy = f'http://{HOST}:{denied.getsockname()[1]}'
            env = dict(safe, HTTP_PROXY=proxy, HTTPS_PROXY=proxy, NO_PROXY=HOST + ',localhost',
                       PRICING_REMOTE_URL=proxy + '/prices', PRICING_HASH_URL=proxy + '/hash', UPDATE_PROXY_URL=proxy)
            with socket.socket() as candidate:
                candidate.bind((HOST, 0))
                port = candidate.getsockname()[1]
            origin = f'http://{HOST}:{port}'
            admin = dict(email='setup-' + secrets.token_hex(10) + '@example.invalid', password=secrets.token_hex(24))
            with stage('headless browser launch'):
                pw = stack.enter_context(sync_playwright())
                browser = start_browser(pw,options)
                browser_version = browser.version
                stack.callback(browser.close)
            denied_statuses = []
            for first in (True, False):
                with stage('first start' if first else 'second start'), launch(package, work, data, port, env) as process:
                    ctx = browser.new_context(locale='zh-CN', service_workers='block', accept_downloads=False)
                    ctx.route('**/*', lambda route: route.continue_() if route.request.url.startswith(origin + '/') else route.abort())
                    ctx.route_web_socket('**/*', lambda ws: ws.close())
                    page = ctx.new_page()
                    page.set_default_timeout(15000)
                    if first:
                        wait_ready(process, port, wizard=True)
                        with stage('wizard listener'):
                            listener(process, port, binary, env)
                        install = wizard(page, origin, database, redis, admin, port)
                    with stage('formal service health'):
                        wait_ready(process, port, wizard=False)
                        listener(process, port, binary, env)
                    with stage('generated key and lock'):
                        if first:
                            saved = snapshot(data, admin)
                        require(snapshot(data, admin) == saved)
                    with stage('functional receipt'):
                        verify_public_build(port, binary, receipt)
                    with stage('reinstall guard'):
                        status, _ = request(port, '/setup/install', payload=install)
                        require(status in (403, 404, 405))
                        denied_statuses.append(status)
                    with stage('first login' if first else 'login after restart'):
                        if not first:
                            page.goto(origin + '/login')
                        login(page, origin, port, admin)
                        ctx.close()
                        require(snapshot(data, admin) == saved)
            require(snapshot(data, admin) == saved and sha256(binary) == digest)
    return dict(schema='sub2redact-windows-setup-v1', environment='isolated_synthetic',
                tested_utc=datetime.now(timezone.utc).isoformat(), executable_sha256=digest,
                wizard=browser_label(options), browser_version=browser_version,
                postgres=16, redis=True, automatic_restart=True, loopback_only=True,
                health_checks=2, admin_logins=2, reinstall_statuses=denied_statuses,
                receipt_matches=2, generated_key_stable=True, config_stable=True, lock_stable=True, cleanup=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('exe', type=Path)
    parser.add_argument('receipt', type=Path, nargs='?', default=Path(__file__).with_name('rc10-verified.json'))
    args = parser.parse_args()
    try:
        print(json.dumps(run(args.exe, args.receipt), indent=2))
    except CheckFailed as error:
        raise SystemExit('Windows setup check failed: ' + str(error)) from None
    except (Exception, KeyboardInterrupt):
        raise SystemExit('Windows setup check interrupted') from None
