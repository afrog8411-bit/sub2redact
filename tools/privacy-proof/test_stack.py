"""Leak detection controls for actual and rotated gateway file output."""
import gzip
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from stack_smoke import EMAIL_MARKER, MARKER, check_gateway_logs


class GatewayMarkers(unittest.TestCase):
    def test_categories_and_email_extraction(self):
        for category in ('EMAIL', 'PHONE', 'PERSON', 'ADDRESS', 'TERM'):
            token = '{{' + category + '_az234567}}'
            self.assertIsNotNone(MARKER.fullmatch(token))
            self.assertEqual(EMAIL_MARKER.findall('Echo ' + token), [token] if category == 'EMAIL' else [])

    def test_invalid_markers(self):
        for token in ('[[SR:' + 'a'*32 + ']]', '{{WORD_abcdefgh}}', '{{EMAIL_abcdefg}}',
                      '{{EMAIL_abcdefghi}}', '{{EMAIL_abcdefg8}}', '{{EMAIL_Abcdefgh}}'):
            self.assertIsNone(MARKER.search(token))
            self.assertIsNone(EMAIL_MARKER.search(token))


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
