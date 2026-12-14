import gzip
import tempfile
import unittest
from pathlib import Path
from verify_retention import SCOPES, verify

MARKER = b"PRIVACY_PROOF_" + b"41" * 16


class GateTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name) / "exports"
        self.control = Path(temp.name) / "positive.txt"
        self.control.write_bytes(MARKER)
        for name in SCOPES:
            d = self.root / name
            d.mkdir(parents=True)
            (d / "export.txt").write_text("synthetic test export: no matching marker")

    def report(self):
        r = verify(self.root, MARKER, self.control)
        self.assertNotIn(MARKER.decode(), repr(r))
        return r

    def test_complete_clean_fixture(self):
        self.assertEqual(self.report()["result"], "not_found")

    def test_missing_surface_is_not_pass(self):
        (self.root / "redis_export" / "export.txt").unlink()
        self.assertEqual(self.report()["result"], "incomplete")

    def test_plaintext_hit(self):
        (self.root / "postgres_export" / "export.txt").write_bytes(MARKER)
        self.assertEqual(self.report()["result"], "found")

    def test_rotated_backup_hit(self):
        (self.root / "backup_export" / "rotated.sql.gz").write_bytes(gzip.compress(MARKER))
        self.assertEqual(self.report()["result"], "found")

    def test_unreadable_or_unsupported(self):
        (self.root / "backup_export" / "unparsed.zip").touch()
        self.assertEqual(self.report()["result"], "incomplete")

    def test_failed_positive_control(self):
        self.control.write_text("control without marker")
        self.assertEqual(self.report()["result"], "incomplete")

    def test_symlink_not_scanned(self):
        (self.root / "magpie" / "linked.txt").symlink_to(self.control)
        self.assertEqual(self.report()["result"], "incomplete")


if __name__ == "__main__":
    unittest.main()
