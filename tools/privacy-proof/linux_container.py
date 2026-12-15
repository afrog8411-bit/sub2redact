"""Optional offline container probe of a locally built static Linux gateway."""
import hashlib
import re
import shutil
import subprocess as sp


def build(tmp, binary):
    context = tmp/'image'
    context.mkdir()
    shutil.copyfile(binary, context/'sub2redact')
    (context/'sub2redact').chmod(0o755)
    (context/'Dockerfile').write_text(
        'FROM scratch\nCOPY sub2redact /sub2redact\nUSER 65534:65534\nENTRYPOINT ["/sub2redact"]\n')
    iid = tmp/'image-id'
    sp.run(['docker','build','--network=none','--iidfile',iid,context],check=True,timeout=120)
    image = iid.read_text().strip()
    if not re.fullmatch('sha256:[0-9a-f]{64}', image):
        raise ValueError('invalid build result')
    if hashlib.sha256((context/'sub2redact').read_bytes()).digest() != hashlib.sha256(binary.read_bytes()).digest():
        raise ValueError('binary copy changed')
    return image


def verify_runtime(tmp, image, binary):
    # Operate only on the exact local artifact, never pull a user-provided tag.
    if not re.fullmatch('sha256:[0-9a-f]{64}', image):
        raise ValueError('pass a local image ID')
    cid = sp.check_output(['docker','create','--network=none','--pull=never',image,'-version'],
                          timeout=25,text=True).strip()
    if not re.fullmatch('[a-f0-9]{64}', cid):
        raise ValueError('invalid fixture id')
    try:
        copied = tmp/'image-binary'
        sp.run(['docker','cp',cid+':/app/sub2api',copied],timeout=45,check=True)
        with copied.open('rb') as a, binary.open('rb') as b:
            if hashlib.file_digest(a,'sha256').digest() != hashlib.file_digest(b,'sha256').digest():
                raise ValueError('image and reviewed executable differ')
    finally:
        sp.run(['docker','rm','-v',cid],check=True,timeout=20)
    return image


def launch(stack, tmp, image, env, prices, log, release=False):
    # The DB, Redis, synthetic upstream and gateway bind only to host loopback.
    name = 'redact-check-' + tmp.name + '-' + ('words' if 'GATEWAY_PRIVACY_WORDS_FILE' in env else 'init')
    args = ['docker','run','--rm','--name',name,'--network=host','--read-only','--cap-drop=ALL',
            '--security-opt=no-new-privileges','--tmpfs','/tmp:rw,nosuid,nodev,mode=1777',
            '--workdir','/tmp','--pull=never']
    values = dict(env, HOME='/tmp', TMPDIR='/tmp', TEMP='/tmp', TMP='/tmp', DATA_DIR='/tmp')
    config = tmp/'config.yaml'
    config.chmod(0o644)  # Inside the private 0700 temporary directory.
    for source, target in [(config,'/tmp/config.yaml'),(prices,str(prices))]:
        args += ['-v', f'{source}:{target}:ro']
    # Only the synthetic log subdirectory is writable to the non-root fixture.
    logs = tmp/'logs'
    logs.chmod(0o777)  # parent remains 0700
    args += ['-v', f'{logs}:/tmp/logs:rw']
    if release:
        args += ['--user','1000:1000']
    else:
        args += ['-v', '/usr/share/zoneinfo:/usr/share/zoneinfo:ro',
                 '-v', '/etc/ssl/certs/ca-certificates.crt:/etc/ssl/certs/ca-certificates.crt:ro']
    for field in ('GATEWAY_PRIVACY_MODEL_DIR','GATEWAY_PRIVACY_WORDS_FILE','GATEWAY_PRIVACY_RECEIPT_FILE'):
        if field in env:
            args += ['-v', f'{env[field]}:{env[field]}:ro']
    for key, value in values.items():
        args += ['-e', f'{key}={value}']
    proc = stack.enter_context(sp.Popen([*args,image],stdout=log,stderr=sp.STDOUT))
    def stop():
        if proc.poll() is None:
            proc.terminate()
            proc.wait(timeout=15)
    stack.callback(stop)
    return proc
