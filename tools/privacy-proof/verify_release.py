"""Offline consistency check for the two isolated stack receipts and binaries."""
import argparse
import datetime as dt
import hashlib
import json
import math
import re
from pathlib import Path

FIELDS = set("""schema build stable_key_guard programming output_check responses_ws application_log_parts
             metadata_checked count_tokens compressed_retry container_image release_image backup proxy
             update_guard environment tested_utc executable_sha256 migrations storage initial_batch retry
             rate_limit_retry codex_sse claude_sse claude_edit codex_goal claude_read policy_checked
             enhanced_available redis_fsync tool_replay prefix panel_checked markers_absent soak rollback""".split())
CLI = ('codex_goal','claude_read','claude_edit','codex_sse','claude_sse')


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


def exact(actual, expected):
    # bool is a subclass of int. A JSON true is not evidence of one billed call.
    if type(actual) is not type(expected):
        return False
    if isinstance(expected, dict):
        return actual.keys() == expected.keys() and all(exact(actual[k], v) for k, v in expected.items())
    if isinstance(expected, list):
        return len(actual) == len(expected) and all(exact(a,b) for a,b in zip(actual,expected))
    return actual == expected


def timestamp(value):
    require(isinstance(value,str) and re.fullmatch(r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?(?:Z|\+00:00)',value),
            'invalid UTC timestamp')
    return dt.datetime.fromisoformat(value)


def verify_rollback(full, prior):
    require(exact(full.get('rollback'), dict(previous_sha256=prior, returns=2, usage_delta=6,
            enhanced_version=1, scoped_words=True, metadata_checked=True, stale_write_status=409,
            policy_db_failure_status=503, policy_db_failure_forwarded=0)), 'rollback')


def verify_backup(record, expected_usage):
    require(exact(record.get('backup'),dict(migrations=record['migrations'], usage=expected_usage,
            policies=1, stats_rows=4, policy_digest_matched=True, usage_digest_matched=True)), 'backup restore')


def verify(candidate, previous, functional, duration):
    current, prior = digest(candidate), digest(previous)
    require(current != prior, 'same binary')
    full, long = [json.loads(path.read_bytes(), object_pairs_hook=pairs)
                  for path in (functional, duration)]
    verify_common(full, long, current)
    for flag in CLI:
        require(full.get(flag) is True, flag)
    verify_rollback(full, prior)
    require(full.get('container_image') is None and full.get('release_image') is False, 'wrong functional mode')
    verify_backup(full,48)
    proxy = full.get('proxy')
    require(exact(proxy,dict(version='1.28.2',statuses=[200,403,422,404,400,400,502],forwarded=1,
                access_rows=7, outage_logged=True,error_log_checked=True,markers_absent=True)), 'proxy retention')
    return current


def verify_common(full, long, current):
    for record in (full, long):
        require(set(record) in (FIELDS,FIELDS|{'browser'}) and record.get('browser') is None,
                'unrecognized receipt fields')
        require(isinstance(record.get('build'),dict) and
                set(record['build']) == {'commit','binary_checked','receipt_match','tested_utc'}, 'build fields')
        require(record['schema'] == 'sub2redact-stack-v1' and
                record['environment'] == 'isolated_synthetic', 'fixture')
        require(record['executable_sha256'] == current, 'candidate digest')
        require(record['storage'] == ['stdout_stderr', 'pg_dump', 'redis_rdb', 'redis_aof']
                and record['redis_fsync'] == 'everysec', 'storage')
        require(exact(record.get('initial_batch'), dict(users=2, masked=9, blocked=1, usage_rows=9))
                and all(exact(record.get(field),dict(attempts=2,usage_rows=1))
                        for field in ('retry','rate_limit_retry')), 'billing')
        for flag in ('update_guard','stable_key_guard','markers_absent','policy_checked','tool_replay',
                     'panel_checked','enhanced_available','metadata_checked','compressed_retry'):
            require(record.get(flag) is True, flag)
        require(type(record.get('application_log_parts')) is int and record['application_log_parts'] > 0,
                'application logs')
        for key, expected in [
            ('programming',dict(interleaved_tools=2, turns=2, usage_rows=2, mismatched_denied=8, restored=True)),
            ('output_check',dict(structured=True, blocked_enum=True, error_sanitized=True, usage_delta=2)),
            ('responses_ws',dict(aliases=3, successful_turns=6, denied=6, local_counts=3, denied_counts=6, usage_delta=6)),
            ('count_tokens',dict(forwarded=2, denied=4, usage_delta=0))]:
            require(exact(record.get(key), expected), key)
        verify_prefix(record)
        require(type(record.get('migrations')) is int and record['migrations'] >= 310, 'schema')
    require(full['migrations'] == long['migrations'], 'schema drift')
    require(full.get('soak','missing') is None and isinstance(long.get('soak'),dict), 'execution types')
    proof = full.get('build')
    require(isinstance(proof,dict) and re.fullmatch('[a-f0-9]{40}',proof.get('commit') or '')
            and proof.get('binary_checked') is True and proof.get('receipt_match') is False
            and proof.get('tested_utc') == '', 'functional build check')
    checked = long.get('build')
    require(isinstance(checked,dict) and checked.get('commit') == proof['commit']
            and checked.get('binary_checked') is True and checked.get('receipt_match') is True
            and timestamp(checked.get('tested_utc')) == timestamp(full.get('tested_utc'))
            and timestamp(long.get('tested_utc')) > timestamp(full['tested_utc']), 'running receipt mismatch')
    require(long.get('release_image') is False and long.get('container_image') is None
            and all(long.get(k) is False for k in CLI)
            and long.get('rollback') is None and long.get('proxy') is None, 'wrong duration mode')
    verify_soak(long)
    verify_backup(long,31+long['soak']['usage'])


def verify_prefix(full):
    prefix = full.get('prefix')
    require(isinstance(prefix, dict) and set(prefix)=={'shared_bytes','history_bytes','isolated','distinct_keys','usage_delta'}
            and prefix.get('isolated') is True
            and prefix.get('distinct_keys') == 3 and prefix.get('usage_delta') == [2, 1, 1]
            and all(type(n) is int for n in prefix['usage_delta'])
            and type(prefix.get('history_bytes')) is int and type(prefix.get('shared_bytes')) is int
            and 130000 <= prefix['history_bytes'] <= prefix['shared_bytes'] <= 2**21,
            'long history or key isolation')


def verify_soak(long):
    soak = long['soak']
    fields = set('seconds forwarded denied usage concurrency interval memory p95_ms stage_p95_ms control'.split())
    require(set(soak) in (fields,fields|{'resources'}) and
            1800 <= soak['seconds'] <= 3610 and type(soak['concurrency']) is int and soak['concurrency'] == 2
            and type(soak['interval']) in (int,float) and soak['interval'] == 1, 'duration or load')
    sent, blocked = soak['forwarded'], soak['denied']
    require(all(type(n) is int and n > 0 for n in (sent, blocked, soak['usage']))
            and sent == soak['usage'] and (sent + blocked) % 2 == 0
            and blocked == (sent + blocked + 36) // 37, 'soak accounting')
    require(len(soak['memory']) == 2 + (sent + blocked) // 120, 'memory samples')
    peak = 0
    for sample in soak['memory']:
        require(set(sample)=={'current_mib','peak_mib'},'unknown memory field')
        now, high = sample['current_mib'], sample['peak_mib']
        require(all(type(n) in (int, float) and math.isfinite(n) for n in (now, high))
                and 0 < now <= high and high >= peak, 'invalid working set')
        peak = high
    require(soak['seconds'] / 10 <= (sent + blocked) / 2 <= math.ceil(soak['seconds']),
            'inconsistent rounds with one-second interval and ten-second timeout')
    require(set(soak['stage_p95_ms']) == {'before_mock','mock','after_mock'},'unexpected timing stages')
    for stage in [soak['p95_ms']] + [soak['stage_p95_ms'][k] for k in
                                     ('before_mock', 'mock', 'after_mock')]:
        require(set(stage) == {'1','4','32','128'} and all(type(n) in (float,int) and
                math.isfinite(n) and n >= 0 for n in stage.values()), 'timings')
    control = soak['control']
    require(set(control)=={'samples','errors','max_interval_ms','max_echo_ms','gateway','redis','postgres'},
            'unknown control field')
    for probe in [control, control['gateway'], control['postgres'], control['redis']]:
        require(probe is control or set(probe)=={'samples','errors','max_ms'},'unexpected probe fields')
        for key in (('max_interval_ms','max_echo_ms') if probe is control else ('max_ms',)):
            require(type(probe.get(key)) in (float,int) and math.isfinite(probe[key]) and probe[key] >= 0, 'probe timing')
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
