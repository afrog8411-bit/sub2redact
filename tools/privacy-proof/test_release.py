import json
from copy import deepcopy
from pathlib import Path
import tempfile
import unittest

from verify_release import digest, verify
from verify_linux import verify_linux, verify_resources


class ReleaseCheck(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        self.args = [root/name for name in ('current', 'previous', 'functional', 'duration')]
        current, previous, _, _ = self.args
        current.write_bytes(b'unit fixture')
        previous.write_bytes(b'other fixture')
        folder = Path(__file__).parent
        # Unit fixtures only. Reuse recorded shapes, then simulate a paired
        # release in the temporary directory. No mock can issue a real receipt.
        self.full = json.loads((folder/'rc10-recovery.json').read_bytes())
        self.full['rollback'] = dict(previous_sha256=digest(previous), returns=2, usage_delta=6,
            enhanced_version=1, scoped_words=True, metadata_checked=True, stale_write_status=409,
            policy_db_failure_status=503, policy_db_failure_forwarded=0)
        self.full['backup']['usage'] = 48
        self.long = deepcopy(self.full)
        self.long.update(rollback=None, proxy=None, tested_utc='2026-12-16T00:01:00Z',
                         soak=json.loads((folder/'rc9-duration.json').read_bytes())['soak'])
        self.long['build'].update(receipt_match=True, tested_utc=self.full['tested_utc'])
        self.long['backup']['usage'] = 31+self.long['soak']['usage']
        for name in ('codex_goal','codex_sse','claude_read','claude_edit','claude_sse'):
            self.long[name] = False
        self.full['executable_sha256'] = self.long['executable_sha256'] = digest(current)

    def check(self):
        for path, data in zip(self.args[2:], (self.full, self.long)):
            path.write_text(json.dumps(data), encoding='utf8')
        return verify(*self.args)

    def test_consistent(self):
        self.assertEqual(self.check(), digest(self.args[0]))

    def test_unexpected_release_fields(self):
        for obj in (self.full, self.long, self.full['build'], self.long['soak']['control'],
                    self.full['prefix'], self.full['proxy'], self.long['soak']['memory'][0]):
            obj['raw_request'] = 'should never appear in a receipt'
            with self.assertRaises(ValueError):
                self.check()
            del obj['raw_request']

    def test_mandatory_protocol_and_log_checks(self):
        for record in (self.full,self.long):
            for field, value in [('stable_key_guard',False), ('metadata_checked',False), ('compressed_retry',1),
                                 ('application_log_parts',0), ('application_log_parts',True)]:
                with self.subTest(field=field):
                    original = record[field]
                    record[field] = value
                    with self.assertRaises(ValueError):
                        self.check()
                    record[field] = original
            for key,change in [('retry',dict(usage_rows=True)), ('rate_limit_retry',dict(attempts=1)),
                    ('programming',dict(restored=False)),('output_check',dict(error_sanitized=False)),
                    ('responses_ws',dict(aliases=2)), ('count_tokens',dict(usage_delta=False)),
                    ('backup',dict(usage=0)),('build',dict(binary_checked=False))]:
                with self.subTest(key=key):
                    old = record[key]
                    record[key] = dict(old,**change)
                    with self.assertRaises(ValueError):
                        self.check()
                    record[key] = old

    def test_no_false_matching_report(self):
        for record, name, value in [(self.full,'receipt_match',True),(self.long,'receipt_match',False),
                            (self.long,'commit','0'*40),(self.long,'tested_utc','2026-01-01T00:00:00Z')]:
            saved = record['build'][name]
            record['build'][name] = value
            with self.assertRaises(ValueError):
                self.check()
            record['build'][name] = saved

    def test_linux_release_and_aggregate(self):
        self.full.update(container_image='sha256:'+'c'*64,release_image=True,rollback=None,proxy=None)
        self.full['backup']['usage'] = 31
        for flag in ('codex_goal','codex_sse','claude_read','claude_edit','claude_sse'):
            self.full[flag] = False
        soak=self.long['soak']
        rows=[]
        for i, memory in enumerate(soak['memory']):
            elapsed = round(i*soak['seconds']/(len(soak['memory'])-1),6)
            row = dict(elapsed_s=elapsed)
            for service,mb in [('gateway',memory['current_mib']),('postgres',50),('redis',10),
                               ('total',memory['current_mib']+60)]:
                factor = 3 if service=='total' else 1
                row[service]=dict(memory_mib=mb,cpu_s=factor*i,cpu_delta_s=factor*i,
                  cpu_pct=factor*100/(elapsed-rows[-1]['elapsed_s']) if i else None)
            rows.append(row)
        r = soak['resources'] = dict(mem_total_mib=3000, samples=rows,
            affinity={k:[0,1,2] for k in ('runner','gateway','postgres')})
        def run():
            for p,d in zip(self.args[2:],(self.full,self.long)):
                p.write_text(json.dumps(d), encoding='utf8')
            return verify_linux(self.args[0],*self.args[2:])
        self.assertEqual(run(),digest(self.args[0]))
        self.full['release_image']=False
        with self.assertRaises(ValueError):
            run()
        for source,k,value in [(r,'mem_total_mib',8192),(r['affinity'],'postgres',[0,1,2,3]),
                (rows[-1]['total'],'memory_mib',1),(rows[-1]['gateway'],'cpu_pct',0),
                (r,'samples',rows[:-1])]:
            old=source[k]
            source[k]=value
            with self.assertRaises(ValueError):
                verify_resources(soak)
            source[k]=old

    def test_proxy_and_restore_required(self):
        for key, fields in [('proxy', dict(access_rows=0, error_log_checked=False, outage_logged=False,
                                          markers_absent=False, forwarded=2, statuses=[])),
                            ('backup', dict(usage=36, stats_rows=0, migrations=309, policies=0,
                                            policy_digest_matched=False, usage_digest_matched=False))]:
            original = self.full.pop(key)
            with self.assertRaises(ValueError):
                self.check()
            for field, value in fields.items():
                with self.subTest(key=key, field=field), self.assertRaises(ValueError):
                    self.full[key] = {**original, field: value}
                    self.check()
            self.full[key] = original

    def test_missing_prefix(self):
        del self.full['prefix']
        with self.assertRaises(ValueError):
            self.check()

    def test_shared_history_and_isolation(self):
        for field, value in [('isolated', False), ('distinct_keys', 2), ('shared_bytes', 100),
                             ('usage_delta', [1, 2, 1]), ('usage_delta', [2, True, 1])]:
            with self.subTest(field=field, value=value):
                original = self.full['prefix'][field]
                self.full['prefix'][field] = value
                with self.assertRaises(ValueError):
                    self.check()
                self.full['prefix'][field] = original

    def test_unverified_update_guard(self):
        for record in (self.full, self.long):
            record['update_guard'] = False
            with self.assertRaises(ValueError):
                self.check()
            record['update_guard'] = True

    def test_missing_edit(self):
        self.full['claude_edit'] = False
        with self.assertRaises(ValueError):
            self.check()

    def test_old_image(self):
        self.full['rollback']['enhanced_version'] = 0
        with self.assertRaises(ValueError):
            self.check()

    def test_missing_proof(self):
        self.long['storage'].remove('redis_aof')
        with self.assertRaises(ValueError):
            self.check()

    def test_foreign_build(self):
        self.long['executable_sha256'] = digest(self.args[1])
        with self.assertRaises(ValueError):
            self.check()

    def test_policy_outage(self):
        self.full['rollback']['policy_db_failure_forwarded'] = 1
        with self.assertRaises(ValueError):
            self.check()

    def test_usage(self):
        self.long['soak']['usage'] += 1
        with self.assertRaises(ValueError):
            self.check()

    def test_empty_control(self):
        self.long['soak']['control']['postgres']['samples'] = 0
        with self.assertRaises(ValueError):
            self.check()

    def test_invalid_memory(self):
        self.long['soak']['memory'][1]['peak_mib'] = 0
        with self.assertRaises(ValueError):
            self.check()

    def test_missing_series(self):
        self.long['soak']['control']['gateway']['samples'] = 1
        with self.assertRaises(ValueError):
            self.check()

class PublishedEvidence(unittest.TestCase):
    def test_rc9_public_receipt_matches_archive(self):
        folder = Path(__file__).resolve().parent
        public = folder.parents[1] / 'frontend/src/features/privacy-proof/stack.json'
        self.assertEqual(public.read_bytes(), (folder/'rc9-outage.json').read_bytes())
