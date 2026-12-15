"""Leak detection controls for actual and rotated gateway file output."""
import gzip
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from stack_smoke import check_gateway_logs


class GatewayFileEvidence(unittest.TestCase):
    def setUp(self):
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.current = self.root / 'gateway.log'
        self.marker = 'synthetic-only@example.invalid'
        self.current.write_bytes(b'/v1/chat/completions 200\n')

    def verify(self):
        return check_gateway_logs(self.root, [self.marker])

    def test_clean_active_and_rotated(self):
        (self.root/'gateway-1.log.gz').write_bytes(gzip.compress(b'startup'))
        self.assertEqual(self.verify(), 2)

    def test_missing_capture(self):
        for data in (b'', b'startup only'):
            self.current.write_bytes(data)
            with self.assertRaises(RuntimeError):
                self.verify()
        self.current.unlink()
        with self.assertRaises(RuntimeError):
            self.verify()

    def test_rotated_body_hit(self):
        (self.root/'gateway-2.log.gz').write_bytes(gzip.compress(self.marker.encode()))
        with self.assertRaisesRegex(RuntimeError, 'file sink retention'):
            self.verify()
