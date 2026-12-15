"""Cross-check Go VCS metadata, source ZIP and a tested executable offline."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import zipfile

from verify_release import pairs


def verify_source(executable, archive, receipt):
    with executable.open('rb') as binary:
        sha = hashlib.file_digest(binary, 'sha256').hexdigest()
    record = json.loads(receipt.read_bytes(), object_pairs_hook=pairs)
    if record['executable_sha256'] != sha:
        raise ValueError('receipt digest mismatch')
    info = subprocess.check_output(['go', 'version', '-m', executable.resolve()],
                                   env=dict(os.environ, GOTOOLCHAIN='local', GOPROXY='off'), timeout=30)
    match = re.findall(rb'(?m)^\s*build\s+vcs\.revision=([0-9a-f]{40})\s*$', info)
    if len(match) != 1 or not re.search(rb'(?m)^\s*build\s+vcs\.modified=false\s*$', info):
        raise ValueError('missing or dirty build metadata')
    if 'build' in record and (record['build'].get('commit') != match[0].decode() or
                              record['build'].get('binary_checked') is not True):
        raise ValueError('reported commit does not match Go VCS metadata')
    if record.get('stable_key_guard') and re.search(rb'(?m)^\s*build\s+GOOS=windows\s*$',info):
        tags=re.findall(rb'(?m)^\s*build\s+-tags=([^\s]+)',info)
        if (not re.search(rb'(?m)^\s*build\s+-trimpath=true\s*$',info) or
                len(tags)!=1 or not {b'embed',b'timetzdata'} <= set(tags[0].split(b','))):
            raise ValueError('missing Windows portable build flags')
    with zipfile.ZipFile(archive) as source:
        if source.comment != match[0] or source.testzip() is not None:
            raise ValueError('source archive revision or CRC mismatch')
    return match[0].decode()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    for arg in ('executable', 'archive', 'receipt'):
        parser.add_argument(arg, type=Path)
    print(verify_source(**vars(parser.parse_args())))
