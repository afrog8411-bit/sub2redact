"""Offline consistency check for the two isolated stack receipts and binaries."""
import argparse
import hashlib
import json
import math
from pathlib import Path


def require(ok, label):
    if not ok:
        raise ValueError(label)


def digest(path):
    with path.open('rb') as f:
        return hashlib.file_digest(f, 'sha256').hexdigest()


def pairs(items):
    result = dict(items)
    require(len(result) == len(items), 'duplicate field')
    return result


def verify(candidate, previous, functional, duration):
    current, prior = digest(candidate), digest(previous)
    require(current != prior, 'same binary')
    full, long = [json.loads(path.read_bytes(), object_pairs_hook=pairs)
                  for path in (functional, duration)]
    verify_common(full, long, current)
    for flag in ('codex_goal', 'claude_read', 'claude_edit', 'codex_sse', 'claude_sse', 'enhanced_available'):
        require(full[flag] is True, flag)
    require(full['rollback'] == dict(previous_sha256=prior, returns=2, usage_delta=6,
            enhanced_version=1, scoped_words=True, stale_write_status=409,
            policy_db_failure_status=503, policy_db_failure_forwarded=0), 'rollback')
    backup = full.get('backup')
    require(isinstance(backup, dict) and backup.get('migrations') == full['migrations']
            and backup.get('usage') == 37 and backup.get('stats_rows') == 4
            and type(backup.get('policies')) is int and backup['policies'] == 1
            and backup.get('policy_digest_matched') is True
            and backup.get('usage_digest_matched') is True, 'backup restore')
    proxy = full.get('proxy')
    require(isinstance(proxy, dict) and proxy.get('version') == '1.28.2'
            and proxy.get('statuses') == [200, 403, 422, 404, 400, 400, 502]
            and type(proxy.get('forwarded')) is int and proxy['forwarded'] == 1
            and proxy.get('access_rows') == 7 and proxy.get('outage_logged') is True and proxy.get('error_log_checked') is True
            and proxy.get('markers_absent') is True, 'proxy retention')
    verify_prefix(full)
    verify_soak(long)
    return current


def verify_common(full, long, current):
    for record in (full, long):
        require(record['schema'] == 'sub2redact-stack-v1' and
                record['environment'] == 'isolated_synthetic', 'fixture')
        require(record['executable_sha256'] == current, 'candidate digest')
        require(record['storage'] == ['stdout_stderr', 'pg_dump', 'redis_rdb', 'redis_aof']
                and record['redis_fsync'] == 'everysec', 'storage')
        require(record['initial_batch'] == dict(users=2, masked=9, blocked=1, usage_rows=9)
                and record['retry'] == dict(attempts=2, usage_rows=1), 'billing')
        for flag in ('update_guard', 'markers_absent', 'policy_checked', 'tool_replay', 'panel_checked'):
            require(record[flag] is True, flag)
    require(full['migrations'] == long['migrations'] >= 310, 'schema drift')


def verify_prefix(full):
    prefix = full.get('prefix')
    require(isinstance(prefix, dict) and prefix.get('isolated') is True
            and prefix.get('distinct_keys') == 3 and prefix.get('usage_delta') == [2, 1, 1]
            and all(type(n) is int for n in prefix['usage_delta'])
            and type(prefix.get('history_bytes')) is int and type(prefix.get('shared_bytes')) is int
            and 130000 <= prefix['history_bytes'] <= prefix['shared_bytes'] <= 2**21,
            'long history or key isolation')


def verify_soak(long):
    soak = long['soak']
    require(1800 <= soak['seconds'] <= 3610 and soak['concurrency'] == 2
            and soak['interval'] == 1, 'duration or load')
    sent, blocked = soak['forwarded'], soak['denied']
    require(all(type(n) is int and n > 0 for n in (sent, blocked, soak['usage']))
            and sent == soak['usage'] and (sent + blocked) % 2 == 0
            and blocked == (sent + blocked + 36) // 37, 'soak accounting')
    require(len(soak['memory']) == 2 + (sent + blocked) // 120, 'memory samples')
    peak = 0
    for sample in soak['memory']:
        now, high = sample['current_mib'], sample['peak_mib']
        require(all(type(n) in (int, float) and math.isfinite(n) for n in (now, high))
                and 0 < now <= high and high >= peak, 'invalid working set')
        peak = high
    require(soak['seconds'] / 10 <= (sent + blocked) / 2 <= math.ceil(soak['seconds']),
            'inconsistent rounds with one-second interval and ten-second timeout')
    for stage in [soak['p95_ms']] + [soak['stage_p95_ms'][k] for k in
                                     ('before_mock', 'mock', 'after_mock')]:
        require(set(stage) == {'1','4','32','128'} and all(type(n) in (float,int) and
                math.isfinite(n) and n >= 0 for n in stage.values()), 'timings')
    control = soak['control']
    for probe in [control, control['gateway'], control['postgres'], control['redis']]:
        require(type(probe['samples']) is int and probe['samples'] >= soak['seconds'] / 5
                and type(probe['errors']) is int and probe['errors'] == 0, 'control probes')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    for field in ('candidate', 'previous', 'functional', 'duration'):
        parser.add_argument(field, type=Path)
    try:
        print('Verified isolated receipts for', verify(**vars(parser.parse_args())))
    except (OSError, ValueError, KeyError, TypeError, OverflowError) as error:
        raise SystemExit('Receipt verification failed: ' + type(error).__name__) from None
