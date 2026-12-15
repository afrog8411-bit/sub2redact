"""Validate the isolated Compose project without starting services or printing its environment."""
import json
from itertools import product
import os
import secrets
import subprocess
from pathlib import Path


def check(ok, field):
    if not ok:
        raise ValueError('unsafe Compose configuration: ' + field)


def verify(config, model, words, receipt=False):
    services = config['services']
    check(config['name'] == 'sub2redact', 'project')
    check(set(services) == {'sub2api', 'redis', 'postgres'}, 'services')
    for name, service in services.items():
        suffix = 'gateway' if name == 'sub2api' else name
        check(service['container_name'] == 'sub2redact-' + suffix, 'container')
        check('network_mode' not in service, 'network mode')
        if name != 'sub2api':
            check(not service.get('ports'), 'database exposure')
        mounts = service['volumes']
        check(len(mounts) == (1 + int(model) + int(words) + int(receipt) if name == 'sub2api' else 1), 'mount count')
        named = [m['source'] for m in mounts if m['type'] == 'volume']
        check(named == [name + '_data'], 'service volume')
        volume = config['volumes'][named[0]]
        check(volume['name'] == 'sub2redact_' + named[0] and not volume.get('external'), 'volume')
    gateway = services['sub2api']
    check(gateway['image'] == 'sub2redact:local' and gateway.get('build'), 'image')
    ports = gateway['ports']
    check(len(ports) == 1 and ports[0]['host_ip'] == '127.0.0.1' and
          ports[0]['published'] == '18080' and ports[0]['target'] == 8080, 'port')
    env = gateway['environment']
    check(env['GATEWAY_CHAT_PRIVACY_PILOT'] == 'true', 'privacy')
    binds = {m['target']: m for m in gateway['volumes'] if m['type'] == 'bind'}
    for enabled, key, target, source in [
        (model, 'GATEWAY_PRIVACY_MODEL_DIR', '/models/astrlink', '/tmp/fixture-model'),
        (words, 'GATEWAY_PRIVACY_WORDS_FILE', '/run/sub2redact/words.json', '/tmp/fixture.json'),
        (receipt, 'GATEWAY_PRIVACY_RECEIPT_FILE', '/run/sub2redact/receipt.json', '/tmp/receipt.json')]:
        check(env.get(key, '') == (target if enabled else ''), key)
        if enabled:
            mount = binds.pop(target)
            check(mount.get('read_only') is True and mount['source'] == source, 'read-only mount')
    check(not binds, 'extra bind')


if __name__ == '__main__':
    root = Path(__file__).resolve().parents[2]
    env = dict(PATH=os.environ['PATH'], HOME=os.environ['HOME'], POSTGRES_PASSWORD=secrets.token_hex(24),
               TOTP_ENCRYPTION_KEY=secrets.token_hex(32),
               ASTRLINK_DIR='/tmp/fixture-model', SUB2REDACT_WORDS_FILE='/tmp/fixture.json',
               SUB2REDACT_RECEIPT_FILE='/tmp/receipt.json')
    for model, words, receipt in product((False, True), repeat=3):
        args = ['docker', 'compose', '--env-file', os.devnull, '-p', 'sub2redact',
                '-f', 'deploy/docker-compose.yml', '-f', 'deploy/docker-compose.sub2redact.yml']
        for enabled, name in [(model, 'astrlink'), (words, 'words'), (receipt, 'receipt')]:
            if enabled:
                args += ['-f', f'deploy/docker-compose.{name}.yml']
        data = subprocess.check_output(args + ['config', '--format', 'json'], cwd=root, env=env, timeout=30)
        resolved = json.loads(data)
        check(resolved['services']['sub2api']['environment']['TOTP_ENCRYPTION_KEY'] == env['TOTP_ENCRYPTION_KEY'],
              'stable key missing')
        verify(resolved, model, words, receipt)
        print('Compose isolation passed', 'model', model, 'words', words, 'receipt', receipt)
