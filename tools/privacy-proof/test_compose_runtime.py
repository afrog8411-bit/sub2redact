"""Unit tests only. No daemon, network, application or Compose subprocess is used."""
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import compose_runtime as runtime


APP = 'sha256:' + 'a' * 64
PG = 'sha256:' + 'b' * 64
CACHE = 'sha256:' + 'c' * 64
RECEIPT = dict(schema='sub2redact-stack-v1', environment='isolated_synthetic', soak=None,
               tested_utc='2026-01-01T00:00:00+00:00', executable_sha256='d' * 64,
               build=dict(commit='e' * 40, binary_checked=True, receipt_match=False),
               stable_key_guard=True, update_guard=True, policy_checked=True, markers_absent=True,
               redis_fsync='everysec', migrations=310)


def original(probe):
    """Use arbitrary service names to catch accidental dependencies on deployment names."""
    env = dict(AUTO_SETUP='true', DATABASE_HOST='database', REDIS_HOST='cache',
               GATEWAY_CHAT_PRIVACY_PILOT='true', TOTP_ENCRYPTION_KEY=probe.values['TOTP_ENCRYPTION_KEY'])
    services = {
        'web': dict(environment=env, build={'context': '..'}, image='gateway:local',
                    ports=[{'published': '18080'}]),
        'database': dict(image='postgres:18-alpine', environment=dict(PGDATA='/var/lib/postgresql/data')),
        'cache': dict(image='redis:8-alpine', environment=dict(REDISCLI_AUTH=probe.values['REDIS_PASSWORD']))}
    for name, target in zip(services, ['/app/data', '/var/lib/postgresql/data', '/data']):
        services[name].update(container_name='shared-' + name, networks=['default'],
                              volumes=[dict(type='volume', source=name, target=target)])
    for k, path in probe.paths.items():
        _, setting, dest = runtime.BINDINGS[k]
        env[setting] = dest
        services['web']['volumes'].append(dict(type='bind', source=str(path), target=dest, read_only=True))
    return dict(name=probe.project, services=services, volumes={k: dict(name='shared-' + k) for k in services})


class Engine:
    """Small stateful double for two complete starts, inspection and scoped cleanup."""
    def __init__(self, probe):
        self.p = probe
        self.generation = 0
        self.calls = []
        self.foreign = self.corrupt = self.replace_volume = self.unhealthy = False

    def cid(self, service):
        return str(self.generation) + {'web': 'a', 'database': 'b', 'cache': 'c'}[service] * 63

    def inspect(self, kind, name):
        if not self.generation:
            return None
        p = self.p
        labels = {**p.labels, runtime.PROJECT: p.project}
        if self.foreign and kind == 'volume':
            labels[runtime.LABEL] = 'unrelated'
        if kind == 'volume':
            return dict(Name=name, Driver='local', Labels=labels,
                        CreatedAt=self.generation if self.replace_volume else 1)
        if kind == 'network':
            return dict(Name=name, Driver='bridge', Internal=True, Labels=labels)
        key, spec = next((k, v) for k, v in p.config['services'].items() if v['container_name'] == name)
        labels[runtime.SERVICE] = key
        mounts = []
        for m in spec['volumes']:
            kind = m['type']
            mounts.append(dict(Type=kind, Name=p.config['volumes'][m['source']]['name'] if kind == 'volume'
                               else None, Source=m['source'], Destination=m['target'], RW=kind == 'volume'))
        return dict(Name='/' + name, Id=self.cid(key), Config=dict(Labels=labels, Image=spec['image']),
                    Image=spec['image'], NetworkSettings=dict(Networks={p.net: {}}), HostConfig={},
                    State=dict(Health=dict(Status='healthy')), Mounts=mounts)

    def __call__(self, args, **options):
        self.calls.append(args)
        p = self.p
        if args[0] == 'image':
            image = {APP: APP, 'postgres:18-alpine': PG, 'redis:8-alpine': CACHE}[args[2]]
            return json.dumps([dict(Id=image, Os='linux', Config={
                'Volumes': {'/var/lib/postgresql': {}} if image == PG else {}})])
        if args[0] == 'compose':
            if 'config' in args:
                return json.dumps(original(p))
            if 'ps' in args:
                return '\n'.join(self.cid(k) for k in p.config['services']) if self.generation else ''
            if 'down' in args:
                self.generation = 0
                return ''
            if 'up' in args:
                self.generation += 1
                if self.unhealthy:
                    raise runtime.Failure('health timeout')
                return ''
        if args[1] == 'inspect':
            obj = self.inspect(args[0], args[2])
            return json.dumps([obj]) if obj else None
        if args[0] != 'exec':
            raise AssertionError('unexpected Docker command')
        command = args[-1]
        if 'sha256sum' in command:
            return 'unchanged-install-marker'
        if command.endswith('/health'):
            return '{"status":"ok"}'
        if command.endswith('/setup/status'):
            return '{"data":{"needs_setup":false}}'
        if command.endswith('/privacy/build'):
            return json.dumps(dict(code=0, data=dict(
                receipt_match=not self.corrupt, binary_sha256=RECEIPT['executable_sha256'],
                tested_utc='2026-01-01T00:00:00Z', commit=RECEIPT['build']['commit'])))
        if command.endswith('/privacy-proof'):
            return '<div id="app"></div><script src="/assets/index-a.js"></script>'
        if command.endswith('/assets/index-a.js'):
            return 'x' * 300
        if command.endswith('/auth/login'):
            return '{"data":{"access_token":"synthetic-token"}}'
        if command.endswith('/privacy/policies'):
            return json.dumps(dict(data=dict(enhanced_available='astrlink' in p.paths,
                keys=[dict(id=3, mode='standard', version=7, name='compose-proof')])))
        if 'psql' in args:
            return '' if 'BEGIN' in options['data'] else '18|/var/lib/postgresql/data|12345|310|1'
        if 'redis-cli' in args:
            return 'PONG' if command == 'ping' else 'OK' if 'SET' in args else p.project
        raise AssertionError('unexpected probe')


class ComposeRuntimeTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.directory = Path(tmp.name)
        receipt = self.directory / 'sample.json'
        receipt.write_text(json.dumps(RECEIPT), encoding='utf-8')
        self.p = runtime.Probe(self.directory, APP, {'receipt': receipt})
        self.engine = Engine(self.p)
        self.p.docker = self.engine

    def test_complete_lifecycle_only_uses_pinned_private_resources(self):
        self.p.paths.update(astrlink=self.directory / 'model', words=self.directory / 'words.json')
        result = self.p.run()
        self.assertTrue(result['cleanup'] and result['model'] and result['words'])
        self.assertEqual(self.engine.generation, 0)
        cfg = json.loads(self.p.filename.read_text(encoding='utf-8'))
        self.assertTrue(cfg['networks']['private']['internal'])
        self.assertEqual(len(cfg['volumes']), 4)
        self.assertEqual({s['image'] for s in cfg['services'].values()}, {APP, PG, CACHE})
        for service in cfg['services'].values():
            self.assertEqual(service['pull_policy'], 'never')
            self.assertFalse({'ports', 'build', 'entrypoint', 'network_mode'} & service.keys())
            self.assertTrue(service['container_name'].startswith(self.p.project + '-'))
            for mount in service['volumes']:
                if mount['type'] == 'bind':
                    self.assertTrue(mount['read_only'])
                    self.assertFalse(mount['bind']['create_host_path'])
        starts = [args for args in self.engine.calls if 'up' in args]
        self.assertEqual(len(starts), 2)
        self.assertIn('--force-recreate', starts[1])
        for args in starts:
            self.assertIn('--no-build', args)
            self.assertEqual(args[args.index('--pull') + 1], 'never')
        for secret in [self.p.values[k] for k in ('ADMIN_PASSWORD', 'TOTP_ENCRYPTION_KEY',
                       'REDIS_PASSWORD', 'POSTGRES_PASSWORD', 'JWT_SECRET')] + ['synthetic-token']:
            self.assertNotIn(secret, json.dumps([self.engine.calls, result]))

    def test_writable_or_wrong_bind_refused(self):
        for change in [{'read_only': False}, {'source': '/tmp/not-the-private-file'}]:
            src = original(self.p)
            src['services']['web']['volumes'][1].update(change)
            with self.assertRaises(runtime.Failure):
                self.p.isolate(src)

    def test_wrong_pgdata_or_external_volume_refused(self):
        src = original(self.p)
        src['services']['database']['environment']['PGDATA'] = '/var/lib/postgresql/18/docker'
        with self.assertRaises(runtime.Failure):
            self.p.isolate(src)
        src = original(self.p)
        src['volumes']['database']['external'] = True
        with self.assertRaises(runtime.Failure):
            self.p.isolate(src)

    def test_existing_names_block_start_and_cleanup(self):
        self.engine.generation = 1
        with self.assertRaisesRegex(runtime.Failure, 'already exists'):
            self.p.run()
        self.assertFalse(any('up' in a or 'down' in a for a in self.engine.calls))

    def test_foreign_labels_forbid_exec_and_down(self):
        self.engine.foreign = True
        with self.assertRaisesRegex(runtime.Failure, 'foreign'):
            self.p.run()
        self.assertFalse(any('down' in a or 'exec' in a for a in self.engine.calls))

    def test_mismatch_and_failed_up_cleanup_only_own_project(self):
        for flag in ('corrupt', 'replace_volume', 'unhealthy'):
            with self.subTest(flag=flag):
                engine = Engine(self.p)
                setattr(engine, flag, True)
                self.p.docker = engine
                self.p.filename.unlink(missing_ok=True)
                with self.assertRaises(runtime.Failure):
                    self.p.run()
                self.assertEqual(engine.generation, 0)
                self.assertEqual(sum('down' in a and '-v' in a for a in engine.calls), 1)

    def test_docker_failure_never_leaks_credentials(self):
        error = subprocess.CompletedProcess([], 1, stdout='credential', stderr='credential')
        with patch('compose_runtime.subprocess.run', return_value=error) as run:
            with self.assertRaises(runtime.Failure) as raised:
                runtime.Probe.docker(self.p, ['compose', 'config'])
            self.assertNotIn('credential', str(raised.exception))
            env = run.call_args.kwargs['env']
            self.assertNotIn('HTTP_PROXY', env)
            self.assertEqual(env['DOCKER_HOST'], 'unix:///var/run/docker.sock')

    def test_receipt_digest_commit_time_and_boolean(self):
        data = dict(binary_sha256=RECEIPT['executable_sha256'], commit=RECEIPT['build']['commit'],
                    receipt_match=True, tested_utc='2026-01-01T00:00:00Z')
        for key, value in [('binary_sha256', '0' * 64), ('commit', '1' * 40),
                           ('tested_utc', '2026-02-01T00:00:00Z'), ('receipt_match', 1)]:
            with self.assertRaises(runtime.Failure):
                runtime.verify_build({'code': 0, 'data': {**data, key: value}}, RECEIPT)

    def test_mutable_target_bad_receipt_and_duplicate_keys_rejected(self):
        with self.assertRaises(runtime.Failure):
            runtime.Probe(self.directory, 'gateway:latest', self.p.paths)
        path = self.p.paths['receipt']
        for raw in ['{"a":1,"a":2}', json.dumps({**RECEIPT, 'soak': {}})]:
            path.write_text(raw)
            with self.assertRaises(runtime.Failure):
                runtime.read_receipt(path)

    def test_private_model_copy_excludes_unrelated_files(self):
        model = self.directory / 'original'
        model.mkdir()
        for name in ('tokenizer.json', 'model_int8.onnx', 'model_int8.onnx_data', 'private.txt'):
            (model / name).write_text('synthetic')
        with tempfile.TemporaryDirectory() as tmp:
            paths = runtime.stage(Path(tmp), self.p.paths['receipt'], model, None)
            self.assertFalse((paths['astrlink'] / 'private.txt').exists())
            self.assertEqual(len(list(paths['astrlink'].iterdir())), 3)
            self.assertEqual(runtime.read_receipt(paths['receipt']), RECEIPT)


if __name__ == '__main__':
    unittest.main()
