"""Compile the probe in a temporary package under a pinned Magpie checkout."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

root = Path(sys.argv[1]).resolve(strict=True)
revision = '4b1d81bd85e183ebbebe097a52c92f1b849547af'
if subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=root, text=True).strip() != revision:
    raise SystemExit('Expected Magpie v0.1.6462')
subprocess.run(['git', 'diff', '--quiet', 'HEAD', '--'], cwd=root, check=True)
with tempfile.TemporaryDirectory(prefix='sub2probe_', dir=root) as package:
    for source in Path(__file__).parent.glob('*.go'):
        shutil.copyfile(source, Path(package) / source.name)
    status = subprocess.run(['go', 'test', '-mod=readonly', '-count=1', '-v', *sys.argv[2:], '.'],
                            cwd=package, env=dict(os.environ, GOWORK='off')).returncode
sys.exit(status)
