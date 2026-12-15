"""Offline Linux Compose acceptance. No builds, published ports or host credentials.

python3 tools/privacy-proof/compose_runtime.py sha256:<local-id> receipt.json \
    [--model-dir /path/to/int8] [--words-file /path/to/synthetic-words.json]
"""
import argparse
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]
ID = re.compile(r'sha256:[0-9a-f]{64}')
LABEL = 'io.sub2redact.compose-proof'
PROJECT = 'com.docker.compose.project'
SERVICE = 'com.docker.compose.service'
BINDINGS = {
    'receipt': ('SUB2REDACT_RECEIPT_FILE', 'GATEWAY_PRIVACY_RECEIPT_FILE', '/run/sub2redact/receipt.json'),
    'astrlink': ('ASTRLINK_DIR', 'GATEWAY_PRIVACY_MODEL_DIR', '/models/astrlink'),
    'words': ('SUB2REDACT_WORDS_FILE', 'GATEWAY_PRIVACY_WORDS_FILE', '/run/sub2redact/words.json'),
}


class Failure(Exception):
    """Only fixed, non-sensitive diagnostics are safe to display."""


def check(ok, reason):
    if not ok:
        raise Failure(reason)


def unique(items):
    result = dict(items)
    check(len(result) == len(items), 'duplicate JSON field')
    return result


def read_receipt(path):
    check(path.is_file() and 0 < path.stat().st_size <= 128 * 1024, 'invalid receipt size')
    data = json.loads(path.read_bytes(), object_pairs_hook=unique)
    check(data['schema'] == 'sub2redact-stack-v1' and data['environment'] == 'isolated_synthetic'
          and data['soak'] is None and data['build']['receipt_match'] is False
          and data['build']['binary_checked'] is True and data['stable_key_guard'] is True
          and data['policy_checked'] is True and data['update_guard'] is True
          and data['markers_absent'] is True and data['redis_fsync'] == 'everysec'
          and re.fullmatch('[0-9a-f]{40}', data['build']['commit'])
          and re.fullmatch('[0-9a-f]{64}', data['executable_sha256']), 'not a functional receipt')
    return data


def verify_build(body, receipt):
    # The gateway checks the complete functional schema and hashes /proc/self/exe.
    proof = body['data']
    check(body['code'] == 0 and set(proof) == {'binary_sha256', 'commit', 'receipt_match', 'tested_utc'}
          and proof['receipt_match'] is True and proof['commit'] == receipt['build']['commit']
          and proof['binary_sha256'] == receipt['executable_sha256']
          and dt.datetime.fromisoformat(proof['tested_utc'].replace('Z', '+00:00')) ==
          dt.datetime.fromisoformat(receipt['tested_utc'].replace('Z', '+00:00')), 'receipt mismatch')


def stage(directory, receipt, model, words):
    # The private parent stays 0700. Mounted children must be readable by the image's non-root user.
    paths = {'receipt': directory / 'receipt.json'}
    if words:
        paths['words'] = directory / 'words.json'
    for source, dest in [(receipt, paths['receipt']), (words, paths.get('words'))]:
        if source:
            check(source.is_file() and not source.is_symlink(), 'invalid file mount')
            shutil.copyfile(source, dest)
            dest.chmod(0o444)
    if model:
        dest = paths['astrlink'] = directory / 'model'
        dest.mkdir()
        for name in ('tokenizer.json', 'model_int8.onnx', 'model_int8.onnx_data'):
            source = model / name
            check(source.is_file() and not source.is_symlink(), 'invalid model file')
            shutil.copyfile(source, dest / name)
            (dest / name).chmod(0o444)
        dest.chmod(0o755)
    return paths


class Probe:
    def __init__(self, directory, image, paths):
        check(ID.fullmatch(image), 'supply an immutable local image ID')
        self.directory, self.image, self.paths = directory, image, paths
        self.proof = read_receipt(paths['receipt'])
        self.project = 'redactcheck-' + secrets.token_hex(12)
        self.labels = {LABEL: secrets.token_hex(16)}
        self.filename = directory / 'runtime.json'
        self.env = dict(PATH='/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin', HOME=str(directory),
                        DOCKER_HOST='unix:///var/run/docker.sock', DOCKER_CONFIG=str(directory / 'docker'),
                        COMPOSE_DISABLE_ENV_FILE='1', TMPDIR=str(directory), LC_ALL='C')
        (directory / 'docker').mkdir(mode=0o700)
        self.values = dict(POSTGRES_USER='fixture', POSTGRES_DB='fixture',
                           POSTGRES_PASSWORD=secrets.token_hex(24), REDIS_PASSWORD=secrets.token_hex(24),
                           ADMIN_EMAIL='fixture@example.invalid', ADMIN_PASSWORD=secrets.token_hex(24),
                           JWT_SECRET=secrets.token_hex(32), TOTP_ENCRYPTION_KEY=secrets.token_hex(32))
        self.values.update({BINDINGS[k][0]: str(path) for k, path in paths.items()})
        self.compose = ['compose', '--env-file', os.devnull, '-p', self.project]

    def docker(self, args, *, data=None, optional=False, variables=None, timeout=45):
        try:
            result = subprocess.run(['docker', *args], input=data, capture_output=True, text=True,
                                    cwd=self.directory, env={**self.env, **(variables or {})}, timeout=timeout)
        except (OSError, subprocess.TimeoutExpired):
            raise Failure('local Docker command failed or timed out') from None
        if result.returncode:
            if optional and re.search(r'no such (object|container|volume|network)|network \S+ not found',
                                      result.stderr, re.I):
                return None
            # docker compose config, inspect and CLI errors can all contain secrets.
            raise Failure('Docker operation failed: ' + args[0])
        return result.stdout.strip()

    def compose_run(self, *args, timeout=45):
        return self.docker([*self.compose, '-f', str(self.filename), *args], timeout=timeout)

    def prepare(self):
        files = ['docker-compose.yml', 'docker-compose.sub2redact.yml']
        files += ['docker-compose.' + name + '.yml' for name in self.paths]
        args = self.compose.copy()
        for name in files:
            args += ['-f', str(ROOT / 'deploy' / name)]
        original = json.loads(self.docker([*args, 'config', '--format', 'json'], variables=self.values))
        self.config = self.isolate(original)
        with self.filename.open('x', encoding='utf-8') as output:
            self.filename.chmod(0o600)
            json.dump(self.config, output)

    def isolate(self, source):
        services = source['services']
        check(source['name'] == self.project and len(services) == 3, 'unexpected Compose project')
        apps = [key for key, service in services.items() if service['environment'].get('AUTO_SETUP') == 'true']
        check(len(apps) == 1, 'automatic installation missing')
        self.app = apps[0]
        env = services[self.app]['environment']
        self.db, self.cache = env['DATABASE_HOST'], env['REDIS_HOST']
        check(set(services) == {self.app, self.db, self.cache} and
              services[self.db]['image'] == 'postgres:18-alpine' and
              services[self.cache]['image'] == 'redis:8-alpine', 'unexpected database services')
        check(env['TOTP_ENCRYPTION_KEY'] == self.values['TOTP_ENCRYPTION_KEY'] and
              env['GATEWAY_CHAT_PRIVACY_PILOT'] == 'true', 'privacy or key configuration')
        self.net = self.project + '-private'
        project = dict(name=self.project, services={}, volumes={}, networks={
            'private': dict(name=self.net, driver='bridge', internal=True, labels=self.labels)})
        for role, key, target in [('gateway', self.app, '/app/data'), ('postgres', self.db,
                                  '/var/lib/postgresql/data'), ('redis', self.cache, '/data')]:
            service = services[key]
            app = key == self.app
            check(not service.get('entrypoint') and not (app and service.get('command')), 'entrypoint override')
            ref = self.image if app else service['image']
            info = json.loads(self.docker(['image', 'inspect', ref]))[0]
            image = info['Id']
            check(ID.fullmatch(image) and (not app or image == self.image) and info['Os'] == 'linux',
                  'local Linux image unavailable')
            # Select fields from the actual resolved service, excluding build, ports and host access.
            spec = {k: service[k] for k in ('environment', 'command', 'healthcheck', 'depends_on',
                                           'ulimits', 'security_opt') if k in service}
            spec.update(image=image, pull_policy='never', restart='no', container_name=self.project + '-' + role,
                        labels=self.labels, networks=['private'], volumes=[])
            project['services'][key] = spec
            mounts = service['volumes']
            named = [v for v in mounts if v['type'] == 'volume']
            check(len(named) == 1 and named[0]['target'] == target and
                  not source['volumes'][named[0]['source']].get('external'), 'unexpected data volume')
            targets = {target: role + '-data'}
            # PG18 declares a parent VOLUME. Name it explicitly to avoid an extra anonymous volume.
            for extra in (info['Config'].get('Volumes') or {}):
                if extra not in targets:
                    check(key == self.db and extra == '/var/lib/postgresql', 'unexpected image volume')
                    targets[extra] = 'postgres-parent'
            for dest, name in targets.items():
                project['volumes'][name] = dict(name=self.project + '-' + name, driver='local', labels=self.labels)
                spec['volumes'].append(dict(type='volume', source=name, target=dest))
            check(len(mounts) == 1 + (len(self.paths) if app else 0), 'unexpected mounts')
            if app:
                for kind, path in self.paths.items():
                    _, setting, dest = BINDINGS[kind]
                    check(env.get(setting) == dest and any(
                        m['type'] == 'bind' and m['source'] == str(path) and m['target'] == dest
                        and m.get('read_only') is True for m in mounts), 'missing read-only overlay')
                    spec['volumes'].append(dict(type='bind', source=str(path), target=dest,
                                                read_only=True, bind={'create_host_path': False}))
                disabled = 'http://127.0.0.1:1'
                env.update(UPDATE_PROXY_URL=disabled, PRICING_REMOTE_URL=disabled + '/prices',
                           PRICING_HASH_URL=disabled + '/hash', HTTP_PROXY=disabled, HTTPS_PROXY=disabled,
                           NO_PROXY='localhost,127.0.0.1,' + self.db + ',' + self.cache)
            if key == self.db:
                check(spec['environment']['PGDATA'] == target, 'PGDATA outside named volume')
        return project

    def owned(self, *, absent=False, complete=False):
        """Check exact names, per-run nonce and Compose labels before exec, recreate or teardown."""
        ids, volumes = {}, {}
        resources = [('network', self.net, None)]
        resources += [('volume', v['name'], key) for key, v in self.config['volumes'].items()]
        resources += [('container', s['container_name'], key) for key, s in self.config['services'].items()]
        for kind, name, key in resources:
            raw = self.docker([kind, 'inspect', name], optional=True)
            if raw is None:
                check(not complete, 'missing isolated ' + kind)
                continue
            check(not absent, 'resource already exists')
            obj = json.loads(raw)[0]
            labels = (obj['Config'] if kind == 'container' else obj).get('Labels') or {}
            check(obj['Name'].lstrip('/') == name and labels.get(PROJECT) == self.project and
                  labels.get(LABEL) == self.labels[LABEL], 'foreign resource, refusing operation')
            if kind == 'network':
                check(obj['Internal'] and obj['Driver'] == 'bridge', 'external network')
            elif kind == 'volume':
                check(obj['Driver'] == 'local' and not obj.get('Options'), 'nonlocal volume')
                volumes[name] = obj['CreatedAt']
            else:
                service = self.config['services'][key]
                check(labels.get(SERVICE) == key and re.fullmatch('[a-f0-9]{64}', obj['Id']) and
                      service['image'] in (obj['Image'], obj['Config']['Image']), 'unexpected container')
                ids[key] = obj['Id']
                if complete:
                    check(obj['State']['Health']['Status'] == 'healthy' and
                          set(obj['NetworkSettings']['Networks']) == {self.net} and
                          not obj['HostConfig'].get('PortBindings'), 'health or network isolation')
                    actual = {(m['Type'], m['Destination'], m['Name'] if m['Type'] == 'volume'
                               else m['Source'], m['RW']) for m in obj['Mounts']}
                    expected = {(m['type'], m['target'], self.config['volumes'][m['source']]['name']
                                 if m['type'] == 'volume' else m['source'], not m.get('read_only', False))
                                for m in service['volumes']}
                    check(actual == expected, 'runtime mounts differ')
        # Project-scoped inventory only. Never ask for other projects or remove orphans.
        check(set(self.compose_run('ps', '--all', '--quiet', '--no-trunc').splitlines()) == set(ids.values()),
              'unexpected project members')
        return ids, volumes

    def execute(self, key, *args, data=None):
        user = ['--user', '1000:1000'] if key == self.app else []
        return self.docker(['exec', '-i', *user, self.ids[key], *args], data=data)

    def sql(self, statement):
        return self.execute(self.db, 'psql', '-X', '-v', 'ON_ERROR_STOP=1', '-qAt',
                            '-U', self.values['POSTGRES_USER'], '-d', self.values['POSTGRES_DB'],
                            data=statement)

    def get(self, route):
        return self.execute(self.app, 'wget', '-q', '-Y', 'off', '-T', '10', '-O', '-',
                            'http://127.0.0.1:8080' + route)

    def policy(self):
        # Only synthetic login data on stdin. No credentials in host arguments or reports.
        login = self.execute(self.app, 'sh', '-ec',
            'wget -q -Y off -T 10 -O - --header="Content-Type: application/json" '
            '--post-data="$(cat)" http://127.0.0.1:8080/api/v1/auth/login',
            data=json.dumps(dict(email='proof@example.invalid', password=self.values['ADMIN_PASSWORD'])))
        token = json.loads(login)['data']['access_token']
        check(isinstance(token, str) and token and not re.search(r'\s', token), 'login failed')
        raw = self.execute(self.app, 'sh', '-ec',
            'wget -q -Y off -T 10 -O - --header="Authorization: Bearer $(cat)" '
            'http://127.0.0.1:8080/api/v1/privacy/policies', data=token)
        result = json.loads(raw)['data']
        check(result['enhanced_available'] is ('astrlink' in self.paths) and len(result['keys']) == 1,
              'policy availability')
        entry = result['keys'][0]
        check(entry['name'] == 'compose-proof' and entry['mode'] == 'standard' and entry['version'] == 7,
              'persisted policy unreadable')
        return entry['id']

    def probe(self, first):
        check(json.loads(self.get('/health'))['status'] == 'ok' and
              json.loads(self.get('/setup/status'))['data']['needs_setup'] is False, 'installation incomplete')
        marker = self.execute(self.app, 'sh', '-ec',
            'test -s /app/data/config.yaml && test -s /app/data/.installed && '
            'grep -Eq "^Uid:[[:space:]]+1000[[:space:]]" /proc/1/status && sha256sum /app/data/.installed')
        verify_build(json.loads(self.get('/api/v1/privacy/build')), self.proof)
        html = self.get('/privacy-proof')
        script = re.search(r'src="(/assets/[a-zA-Z0-9_.-]+\.js)"', html)
        check('id="app"' in html and script and len(self.get(script[1])) > 256, 'public frontend missing')
        check(self.execute(self.cache, 'redis-cli', 'ping') == 'PONG', 'Redis unavailable')
        if first:
            check(self.execute(self.cache, 'redis-cli', 'SET', 'proof:volume', self.project, 'NX') == 'OK',
                  'Redis volume was not fresh')
            self.sql("""
                BEGIN;
                INSERT INTO users(email,password_hash)
                    SELECT 'proof@example.invalid',password_hash FROM users
                    WHERE role='admin' AND email='fixture@example.invalid';
                WITH k AS (INSERT INTO api_keys(user_id,key,name)
                    SELECT id,'sk-'||replace(gen_random_uuid()::text,'-',''),'compose-proof'
                    FROM users WHERE email='proof@example.invalid' RETURNING id)
                INSERT INTO privacy_key_policy(key_id,mode,version) SELECT id,'standard',7 FROM k;
                COMMIT;
            """)
        check(self.execute(self.cache, 'redis-cli', 'GET', 'proof:volume') == self.project, 'Redis data lost')
        db = self.sql("""
            SELECT current_setting('server_version_num')::int/10000, current_setting('data_directory'),
                   system_identifier, (SELECT count(*) FROM schema_migrations),
                   (SELECT count(*) FROM users WHERE role='admin' AND email='fixture@example.invalid')
            FROM pg_control_system();
        """).split('|')
        check(len(db) == 5 and db[:2] == ['18', '/var/lib/postgresql/data'] and db[2].isdigit() and
              db[3:] == [str(self.proof['migrations']), '1'], 'PostgreSQL version, cluster or setup mismatch')
        return marker, db[2], self.policy()

    def run(self):
        self.prepare()
        self.owned(absent=True)
        up = ['up', '-d', '--pull', 'never', '--no-build', '--wait', '--wait-timeout', '180']
        try:
            self.compose_run(*up, timeout=240)
            self.ids, volumes = self.owned(complete=True)
            before = self.probe(True)
            previous = self.ids
            self.owned(complete=True)
            self.compose_run(*up, '--force-recreate', timeout=240)
            self.ids, after = self.owned(complete=True)
            check(not set(previous.values()).intersection(self.ids.values()), 'containers were not recreated')
            check(volumes == after and self.probe(False) == before, 'persistence mismatch')
        finally:
            self.owned()
            self.compose_run('down', '-v', timeout=120)
            self.owned(absent=True)
        return dict(schema='sub2redact-compose-v1', image=self.image, commit=self.proof['build']['commit'],
                    executable_sha256=self.proof['executable_sha256'], auto_setup=True, postgres_major=18,
                    redis=True, health=True, receipt_match=True, public_page=True, policy_persisted=True,
                    same_volumes=True, model='astrlink' in self.paths, words='words' in self.paths, cleanup=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('image')
    parser.add_argument('receipt', type=Path)
    parser.add_argument('--model-dir', type=Path)
    parser.add_argument('--words-file', type=Path)
    args = parser.parse_args()
    try:
        with tempfile.TemporaryDirectory(prefix='redact-proof-', dir='/tmp') as tmp:
            directory = Path(tmp)
            files = stage(directory, args.receipt, args.model_dir, args.words_file)
            print(json.dumps(Probe(directory, args.image, files).run()))
    except Failure as exc:
        parser.exit(1, 'Compose proof failed: ' + str(exc) + '\n')
    except Exception:
        parser.exit(1, 'Compose proof failed: invalid input or unexpected runtime response\n')


if __name__ == '__main__':
    main()
