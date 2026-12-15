import hashlib
import json
from pathlib import Path
import shutil
from tempfile import TemporaryDirectory
import unittest

from verify_package import read, verify_ancillary, verify_manifest


class PackageEvidence(unittest.TestCase):
    def setUp(self):
        work = TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        folder = Path(__file__).resolve().parent
        for name in ('rc10-audit-stores', 'rc10-quality', 'rc10-verified', 'rc10-live-ui',
                     'rc10-windows-setup', 'rc10-standard', 'rc10-linux-standard',
                     'rc10-linux-container', 'rc10-compose', 'rc10-compose-standard'):
            shutil.copyfile(folder/(name+'.json'), self.root/(name+'.json'))

    def verify(self, linux=False):
        return verify_ancillary(self.root,read(self.root,'rc10-linux-container' if linux else 'rc10-verified'),linux)

    def test_evidence_pairing(self):
        self.assertEqual(self.verify(True),self.verify())
        for name,field,value in [('rc10-audit-stores','plain_digest_absent',False),
                ('rc10-compose','image','sha256:'+'f'*64),
                ('rc10-compose-standard','model',True), ('rc10-live-ui','executable_sha256','f'*64),
                ('rc10-windows-setup','automatic_restart',False),('rc10-standard','enhanced_available',True)]:
            file=self.root/(name+'.json')
            payload=file.read_bytes()
            changed=json.loads(payload)
            changed[field]=value
            file.write_text(json.dumps(changed),encoding='utf8')
            with self.subTest(name=name), self.assertRaises(ValueError):
                self.verify('compose' in name)
            file.write_bytes(payload)

    def test_no_payload_or_credential_leak_accepted_as_quality_pass(self):
        file=self.root/'rc10-quality.json'
        initial=json.loads(file.read_bytes())
        for group,field,value in [('email','full_leak',1),('phone','partial_leak',1),
                ('credential','blocked',159),('negative','changed_or_blocked',10)]:
            changed=json.loads(json.dumps(initial))
            changed['regression']['standard']['groups'][group][field]=value
            file.write_text(json.dumps(changed),encoding='utf8')
            with self.subTest(label=group),self.assertRaises(ValueError):
                self.verify()

    def test_manifest_requires_exact_files(self):
        folder=self.root/'package'
        folder.mkdir()
        file=folder/'sample'
        file.write_bytes(b'fixture')
        sums=folder/'SHA256SUMS.txt'
        h=hashlib.sha256(file.read_bytes()).hexdigest()
        line=h+'  sample\n'
        sums.write_text(line,encoding='utf8')
        self.assertEqual(verify_manifest(folder),1)
        for body in ['',line*2,line.replace('sample','../sample'),line.replace('sample','/sample'),
                     line.replace('sample','sub\\sample'),line.replace('sample','file:data')]:
            sums.write_text(body,encoding='utf8')
            with self.assertRaises(ValueError):
                verify_manifest(folder)
        sums.write_text(line,encoding='utf8')
        (folder/'extra').write_bytes(b'no')
        with self.assertRaises(ValueError):
            verify_manifest(folder)
        file.write_bytes(b'different')
        with self.assertRaises(ValueError):
            verify_manifest(folder)
