"""Exercise protected prompt audit stores with a throwaway Postgres + Redis."""
import argparse
import contextlib
import datetime as dt
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import subprocess as sp
import time

from stack_smoke import BACKEND, DOCKER, HOST, ROOT, check, docker


def sha256(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream,'sha256').hexdigest()


def run(binary, risks):
    password = secrets.token_hex(24)
    cmd = ['python3', '-I', '-B', 'tools/privacy-proof/stack_real_redis.py',
           os.environ['PRIVACY_REDIS_SERVER'], 'everysec']
    if os.name == 'nt':
        cmd = ['wsl.exe', '-d', os.environ.get('PRIVACY_WSL_DISTRO','AssetPiValidation'), '--exec', *cmd]
    with contextlib.ExitStack() as stack:
        redis = stack.enter_context(sp.Popen(cmd, cwd=ROOT, stdin=sp.PIPE, stdout=sp.PIPE))
        stack.callback(redis.stdin.close)
        redis_port = int(redis.stdout.readline())
        cid = docker('create', '--pull=never', '--tmpfs', '/var/lib/postgresql/data:rw,size=256m',
                     '-p','127.0.0.1::5432','-e','POSTGRES_PASSWORD='+password,'pgvector/pgvector:pg16')
        check(re.fullmatch(r'[a-f0-9]{64}', cid), 'invalid fixture id')
        stack.callback(docker,'rm','-fv',cid)
        docker('start',cid)
        host, port = docker('port',cid,'5432/tcp').split(':')
        check(host == HOST and port.isdecimal(), 'PostgreSQL must be loopback only')
        for _ in range(40):
            if sp.run([DOCKER,'exec',cid,'pg_isready','-h',HOST],capture_output=True,timeout=10).returncode == 0:
                break
            time.sleep(.25)
        else:
            raise RuntimeError('database unavailable')
        env = dict(os.environ, PROMPT_AUDIT_TEST_REDIS_ADDR=f'{HOST}:{redis_port}',
                   PROMPT_AUDIT_TEST_POSTGRES_DSN=f'postgres://postgres:{password}@{HOST}:{port}/postgres?sslmode=disable',
                   PRIVACY_AUDIT_SNAPSHOT='1')
        result = sp.run([binary,'-test.run=^TestPrivacy(Audit|Snapshot)','-test.count=1','-test.v'],
                        cwd=BACKEND/'internal/securityaudit', env=env, timeout=90, capture_output=True)
        if result.returncode:
            for name in re.findall(rb'--- FAIL: (TestPrivacy[A-Za-z]+)', result.stdout):
                print('failed check', name.decode('ascii'))
        count = result.stdout.count(b'--- PASS: TestPrivacy')
        check(result.returncode == 0 and count == 3 and b'SKIP' not in result.stdout,
              f'isolated audit checks failed, completed {count} of 3')
        risk = sp.run([risks,'-test.run=^TestPrivacyModerationFingerprintSnapshot$','-test.count=1','-test.v'],
                      cwd=BACKEND/'internal/repository',env=env,timeout=90,capture_output=True)
        check(risk.returncode==0 and b'--- PASS: TestPrivacyModerationFingerprintSnapshot ' in risk.stdout
              and b'SKIP' not in risk.stdout,'flagged input fingerprint check failed')
        prompt = b'synthetic privacy risk sample'
        needles = [b'synthetic-review-only@outlook.com',prompt,hashlib.sha256(b'text:'+prompt).hexdigest().encode()]
        for needle in needles:
            redis.stdin.write(needle+b'\n')
            redis.stdin.flush()
            check(redis.stdout.readline().strip() == b'true', 'audit snapshot check failed')
        dump = sp.run([DOCKER,'exec',cid,'pg_dump','--data-only','-U','postgres','postgres'],
                      capture_output=True,check=True,timeout=60).stdout
        check(b'COPY public.prompt_audit_events' in dump and b'COPY public.prompt_audit_jobs' in dump
              and all(needle not in dump for needle in needles), 'audit dump check failed')
        return dict(schema='sub2redact-prompt-store-v2', environment='isolated_synthetic',
                    tested_utc=dt.datetime.now(dt.timezone.utc).isoformat(),
                    audit_test_sha256=sha256(binary),risk_test_sha256=sha256(risks),
                    checks=count+1, sync_event=True, async_event=True, ephemeral_queue_encrypted=True,
                    keyed_risk_fingerprint=True, plain_digest_absent=True,
                    cross_job_rejected=True, ttl_checked=True, storage=['pg_dump','redis_rdb','redis_aof'],
                    markers_absent=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('test_binary',type=Path)
    parser.add_argument('risk_test_binary',type=Path)
    args = parser.parse_args()
    print(json.dumps(run(args.test_binary.resolve(strict=True),args.risk_test_binary.resolve(strict=True)),indent=2))
