import hashlib
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
from zipfile import ZipFile

from verify_source import verify_source


class SourceCheck(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.exe, self.src, self.receipt = [Path(folder.name)/n for n in ('program', 'source.zip', 'receipt')]
        self.exe.write_bytes(b'synthetic')
        self.receipt.write_text(json.dumps({'executable_sha256': hashlib.sha256(b'synthetic').hexdigest()}))
        with ZipFile(self.src, 'w') as archive:
            archive.comment = b'a'*40
            archive.writestr('fixture', 'test')

    def check(self, revision=b'a'*40, dirty=b'false'):
        info = b'\tbuild\tvcs.revision='+revision+b'\n\tbuild\tvcs.modified='+dirty+b'\n'
        with patch('verify_source.subprocess.check_output', return_value=info):
            return verify_source(self.exe, self.src, self.receipt)

    def test_match(self):
        self.assertEqual(self.check(), 'a'*40)

    def test_reported_revision(self):
        receipt = json.loads(self.receipt.read_bytes())
        receipt['build'] = dict(commit='b'*40,binary_checked=True)
        self.receipt.write_text(json.dumps(receipt))
        with self.assertRaises(ValueError):
            self.check()
        receipt['build']['commit'] = 'a'*40
        self.receipt.write_text(json.dumps(receipt))
        self.assertEqual(self.check(),'a'*40)

    def test_dirty_or_wrong_revision(self):
        for args in [dict(dirty=b'true'), dict(revision=b'b'*40), dict(revision=b'')]:
            with self.subTest(args=args), self.assertRaises(ValueError):
                self.check(**args)

    def test_wrong_binary(self):
        self.exe.write_bytes(b'other')
        with self.assertRaises(ValueError):
            self.check()

    def test_portable_windows_flags(self):
        payload=json.loads(self.receipt.read_bytes())
        payload['stable_key_guard']=True
        self.receipt.write_text(json.dumps(payload))
        info=(b'\tbuild\tvcs.revision='+b'a'*40+b'\n\tbuild\tvcs.modified=false\n'
              b'\tbuild\tGOOS=windows\n\tbuild\t-trimpath=true\n\tbuild\t-tags=embed,timetzdata\n')
        with patch('verify_source.subprocess.check_output',return_value=info):
            self.assertEqual(verify_source(self.exe,self.src,self.receipt),'a'*40)
        for flag in [b'-trimpath=true',b',timetzdata',b'embed,']:
            with self.subTest(flag=flag),patch('verify_source.subprocess.check_output',
                                               return_value=info.replace(flag,b'')):
                with self.assertRaises(ValueError):
                    verify_source(self.exe,self.src,self.receipt)
