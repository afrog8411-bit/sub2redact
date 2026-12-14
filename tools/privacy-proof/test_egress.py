import json
import unittest
from egress import verify_case


class CaptureTests(unittest.TestCase):
    def setUp(self):
        self.case = dict(forbidden=['合成标记'], expected='send')

    def test_missing_capture(self):
        self.assertFalse(verify_case(self.case, [])['passed'])

    def test_plaintext_rejected(self):
        receipt = verify_case(self.case, [{'text': '合成标记'}])
        self.assertFalse(receipt['passed'])
        self.assertNotIn('合成标记', json.dumps(receipt, ensure_ascii=False))

    def test_nested_retry(self):
        retry = {'args': json.dumps({'text': '合成标记'})}
        self.assertFalse(verify_case(self.case, [{'text': 'ok'}, retry])['passed'])

    def test_control_and_block(self):
        case = dict(self.case, expected='control')
        self.assertTrue(verify_case(case, [{'text':'合成标记'}])['passed'])
        self.assertFalse(verify_case(case, [{'text':'hello'}])['passed'])
        case['expected'] = 'block'
        self.assertFalse(verify_case(case, [])['passed'])
        case['blocked'] = True
        self.assertTrue(verify_case(case, [])['passed'])
        self.assertFalse(verify_case(case, [{'text':'ok'}])['passed'])

    def test_clean(self):
        self.assertTrue(verify_case(self.case, [{'text':'ok'}])['passed'])
        for bad in [{}, {'text': ''}, None]:
            self.assertFalse(verify_case(self.case, [bad])['passed'])
