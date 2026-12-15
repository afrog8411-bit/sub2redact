import unittest
from pathlib import Path
import tempfile

from quality_report import GROUPS, read_log, wilson


class QualityReport(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name)/'test.log'
        rows = ['independent corpus='+'b'*64+' local_model=true n=1824']
        for name,n in GROUPS.items():
            if name == 'credential':
                fields = f'predictions=0 blocked={n}'
            elif name == 'negative':
                fields = 'predictions=0 blocked=0 changed_or_blocked=0'
            else:
                fields = f'predictions={n} blocked=0 exact={n} fp=0 missed=0'
            rows.append(f'independent kind={name} families=16 n={n} {fields} boundary=0 full_leak=0 partial_leak=0 '
                        'invalid=0 restore_errors=0 retained=0 unavailable=0 unsupported=0 other_errors=0 panics=0')
        self.log = '\n'.join(rows+['--- PASS: TestPrivacyIndependent (0.12s)','ok  test/internal/privacy 0.133s'])

    def score(self, report, mode=True):
        self.path.write_text(report,encoding='utf8')
        return read_log(self.path,mode,True)[1]

    def test_complete(self):
        data = self.score(self.log)
        self.assertTrue(data['passed'])
        self.assertEqual(data['groups']['name']['recall_ci95_percent'],[98.522,100])
        self.assertEqual(wilson(0,640),[0,.597])

    def test_marker_mismatch(self):
        for old,new in [('partial_leak=0','partial_leak=1'),('local_model=true','local_model=false'),
                        ('kind=phone','kind=email'),('exact=256','exact=1'),
                        ('restore_errors=0','restore_errors=1'),('changed_or_blocked=0','changed_or_blocked=7')]:
            with self.subTest(field=old),self.assertRaises(ValueError):
                self.score(self.log.replace(old,new,1))
