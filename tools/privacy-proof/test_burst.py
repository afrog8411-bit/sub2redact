import unittest
from pathlib import Path

from check_burst import check


class BurstGate(unittest.TestCase):
    def setUp(self):
        self.sample = (Path(__file__).parent/'rc8-burst.txt').read_text(encoding='utf8')
        self.boundary = self.sample.replace('4.1738272s', '1500ms').replace('4.0439698s', '1.2s')

    def test_boundary(self):
        self.assertIn('target met', check(self.boundary))
        with self.assertRaisesRegex(ValueError, 'missed'):
            check(self.boundary.replace('1500ms', '1501ms'))

    def test_fast_denials_do_not_hide_slow_replies(self):
        for path in Path(__file__).parent.glob('rc8-burst*.txt'):
            with self.subTest(path=path), self.assertRaisesRegex(ValueError, 'missed'):
                check(path.read_text(encoding='utf8'))

    def test_incomplete(self):
        for text in (self.boundary.replace('n=52', 'n=51'), self.boundary + 'FAIL',
                     self.boundary.split('ok')[0], self.boundary * 2):
            with self.assertRaisesRegex(ValueError, 'incomplete'):
                check(text)
