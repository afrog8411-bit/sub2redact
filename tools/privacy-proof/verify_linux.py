"""Linux smoke and soak only. Does not qualify desktop clients or rollback."""
import argparse
import json
import re
from pathlib import Path

from verify_release import digest, pairs, require, verify_common, verify_prefix, verify_soak


def verify_linux(binary, container, duration):
    current = digest(binary)
    smoke, long = [json.loads(path.read_bytes(), object_pairs_hook=pairs)
                   for path in (container, duration)]
    verify_common(smoke, long, current)
    require(re.fullmatch('sha256:[0-9a-f]{64}', smoke.get('container_image') or '')
            and long['container_image'] is None, 'wrong execution modes')
    verify_soak(long)
    for record, extra in [(smoke, 0), (long, long['soak']['usage'])]:
        verify_prefix(record)
        require(record['enhanced_available'] is True, 'model unavailable')
        require(record['backup'] == dict(migrations=record['migrations'], usage=20+extra,
                policies=1, stats_rows=2, policy_digest_matched=True, usage_digest_matched=True),
                'restored records differ')
    return current


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('binary', 'container', 'duration'):
        parser.add_argument(name, type=Path)
    print('Linux isolated checks:', verify_linux(**vars(parser.parse_args())))
