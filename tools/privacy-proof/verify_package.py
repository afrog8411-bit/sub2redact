"""Check an unpacked RC10 candidate entirely offline. No server or Docker daemon is started."""
import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import zipfile

from verify_image import verify_image
from verify_linux import verify_linux
from verify_release import (digest, exact, pairs, require, timestamp, verify, verify_backup)
from verify_source import verify_source


def verify_manifest(root):
    checked=set()
    for line in (root/'SHA256SUMS.txt').read_text(encoding='utf8').splitlines():
        sha, sep, path = line.partition('  ')
        parts=PurePosixPath(path)
        require(sep and re.fullmatch('[0-9a-f]{64}',sha) and path and not parts.is_absolute() and
                '..' not in parts.parts and str(parts)==path and not any(c in path for c in ':\\\0') and
                path not in checked, 'invalid or duplicate checksum entry')
        target=root/parts
        require(target.resolve().is_relative_to(root.resolve()) and target.is_file() and
                not target.is_symlink() and digest(target)==sha,'file checksum')
        checked.add(path)
    require(checked and checked=={p.relative_to(root).as_posix() for p in root.rglob('*')
            if p.is_file() and p!=root/'SHA256SUMS.txt' and '__pycache__' not in p.parts},
            'unexpected or missing files; run against a fresh unpacked package')
    return len(checked)


def read(folder,name):
    return json.loads((folder/(name+'.json')).read_bytes(),object_pairs_hook=pairs)


def verify_ancillary(folder, full, linux):
    audit=read(folder,'rc10-audit-stores')
    require(audit.get('schema')=='sub2redact-prompt-store-v2' and audit.get('environment')=='isolated_synthetic'
            and audit.get('checks')==4 and audit.get('storage')==['pg_dump','redis_rdb','redis_aof']
            and all(audit.get(k) is True for k in ('sync_event','async_event','ephemeral_queue_encrypted',
                'keyed_risk_fingerprint','plain_digest_absent','cross_job_rejected','ttl_checked','markers_absent'))
            and all(re.fullmatch('[0-9a-f]{64}',audit.get(k,''))
                    for k in ('audit_test_sha256','risk_test_sha256')), 'incomplete isolated store checks')
    timestamp(audit['tested_utc'])
    quality=read(folder,'rc10-quality')
    require(quality['schema']=='sub2redact-quality-v1' and quality['environment']=='isolated_synthetic'
            and re.fullmatch('[0-9a-f]{64}',quality['corpus_digest']) and
            re.fullmatch('[0-9a-f]{64}',quality['corpus_file_sha256']), 'quality identifiers')
    for mode in ('standard','enhanced'):
        for phase in ('initial','regression'):
            results=quality[phase][mode]
            require(results['local_model'] is (mode=='enhanced') and
                    set(results['groups'])=={'name','address','phone','email','negative','credential'},
                    'incomplete or wrong evaluation mode')
            for key,row in results['groups'].items():
                n={'negative':640,'credential':160}.get(key,256)
                require(row['n']==n,'sample drift')
                if phase=='regression':
                    require(row['passed'] is True and all(exact(row[k],0) for k in
                            ('full_leak','partial_leak','invalid','restore_errors','retained','unavailable',
                             'unsupported','other_errors','panics')), 'regression error')
                    if key=='negative':
                        require(row['changed_or_blocked']*100<=n,'false positive rate')
                    elif key=='credential':
                        require(row['blocked']==n,'credential missed')
                    else:
                        require(row['exact']*100>=95*max(n,row['predictions']),'precision or recall')
    standard=read(folder,'rc10-linux-standard' if linux else 'rc10-standard')
    require(standard['environment']=='isolated_synthetic' and standard['executable_sha256']==full['executable_sha256']
            and standard['build']['commit']==full['build']['commit'] and standard['build']['binary_checked'] is True
            and standard['enhanced_available'] is False and standard['policy_checked'] is True
            and standard['markers_absent'] is True and standard['stable_key_guard'] is True
            and exact(standard['backup'],dict(migrations=full['migrations'], usage=29, policies=0, stats_rows=4,
                         policy_digest_matched=True,usage_digest_matched=True)), 'no-model checks')
    if linux:
        for name,enabled in [('rc10-compose',True),('rc10-compose-standard',False)]:
            report=read(folder,name)
            require(exact(report,dict(schema='sub2redact-compose-v1', image=full['container_image'],
                    commit=full['build']['commit'],executable_sha256=full['executable_sha256'],
                    auto_setup=True, postgres_major=18, redis=True, health=True, receipt_match=True,
                    public_page=True,policy_persisted=True,same_volumes=True,model=enabled,words=enabled,cleanup=True)),
                    'Compose image or persistence')
    else:
        setup=read(folder,'rc10-windows-setup')
        require(setup['schema']=='sub2redact-windows-setup-v1' and setup['environment']=='isolated_synthetic'
                and setup['executable_sha256']==full['executable_sha256']
                and setup['wizard'] in ('edge','chromium-headless-shell') and setup['postgres']==16
                and all(setup[k] is True for k in ('loopback_only','redis','automatic_restart','generated_key_stable',
                    'config_stable','lock_stable','cleanup')) and setup['receipt_matches']==2 and setup['health_checks']==2
                and setup['admin_logins']==2 and len(setup['reinstall_statuses'])==2
                and all(status in (403,404,405) for status in setup['reinstall_statuses']), 'Windows setup evidence')
        ui=read(folder,'rc10-live-ui')
        require(ui['executable_sha256']==full['executable_sha256'] and ui['build']['commit']==full['build']['commit']
                and ui['build']['binary_checked'] is True and ui['build']['receipt_match'] is True
                and timestamp(ui['build']['tested_utc'])==timestamp(full['tested_utc'])
                and ui['markers_absent'] is True and exact(ui['browser'],dict(widths=[360,1440],
                    policy_version=6,receipt_match=True,summary_days=7,writes=4,last_mode='standard',
                    live=True,forwarded=0)),'embedded UI evidence')
        verify_backup(ui,31)
    return quality['corpus_file_sha256']


def check_package(root):
    count=verify_manifest(root)
    folder=root/'tools'/'privacy-proof'
    linux=(root/'sub2redact').is_file()
    name='sub2redact' if linux else 'sub2redact.exe'
    binary,previous=root/name,root/'rollback'/name
    functional='rc10-linux-container' if linux else 'rc10-verified'
    full=read(folder,functional)
    program=folder/(functional+'.json')
    source=root/'sources'/'sub2redact-source-5078bf8.zip'
    recovery=root/'sources'/'sub2redact-source-71c54a8.zip'
    corpus=verify_ancillary(folder,full,linux)
    with zipfile.ZipFile(source) as src:
        with src.open('sub2redact/backend/internal/privacy/independent_corpus_test.go') as f:
            require(hashlib.file_digest(f,'sha256').hexdigest()==corpus,'evaluation source drift')
    if linux:
        sha=verify_linux(binary,program,folder/'rc10-linux-duration.json',previous,folder/'rc10-linux-rollback.json')
        verify_image(binary,root/'image.tar',source,program)
        verify_image(previous,root/'rollback'/'image.tar',recovery,folder/'rc10-linux-recovery.json')
    else:
        sha=verify(binary,previous,program,folder/'rc10-duration.json')
        verify_source(binary,source,program)
        verify_source(previous,recovery,folder/'rc10-recovery.json')
    return dict(platform='linux' if linux else 'windows',checked_files=count,
                commit=full['build']['commit'],executable_sha256=sha)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('root',type=Path,nargs='?',default=Path(__file__).resolve().parents[2])
    try:
        print(json.dumps(check_package(parser.parse_args().root)))
    except Exception as e:
        raise SystemExit('Package check failed: '+(str(e) if type(e) is ValueError else type(e).__name__)) from None
