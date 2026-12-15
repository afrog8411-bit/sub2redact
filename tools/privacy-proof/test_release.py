import json
from pathlib import Path
import tempfile
import unittest

from verify_release import digest, verify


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
        self.full = json.loads((folder/'rc9-outage.json').read_bytes())
        self.long = json.loads((folder/'rc9-duration.json').read_bytes())
        self.full['executable_sha256'] = self.long['executable_sha256'] = digest(current)
        self.full['rollback']['previous_sha256'] = digest(previous)

    def check(self):
        for path, data in zip(self.args[2:], (self.full, self.long)):
            path.write_text(json.dumps(data), encoding='utf8')
        return verify(*self.args)

    def test_consistent(self):
        self.assertEqual(self.check(), digest(self.args[0]))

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
    def test_rc7_public_receipt_matches_archive(self):
        folder = Path(__file__).resolve().parent
        public = folder.parents[1] / 'frontend/src/features/privacy-proof/stack.json'
        self.assertEqual(json.loads(public.read_bytes()),
                         json.loads((folder/'rc7-verified.json').read_bytes()))
