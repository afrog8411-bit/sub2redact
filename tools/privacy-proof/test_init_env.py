from contextlib import redirect_stdout
import io
import os
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from init_env import settings, write_env


class NewInstall(unittest.TestCase):
    def test_unique_and_validated(self):
        values=settings('ops@example.invalid')
        names=['POSTGRES_PASSWORD','REDIS_PASSWORD','JWT_SECRET','TOTP_ENCRYPTION_KEY']
        self.assertEqual(len(set(values[k] for k in names)),4)
        for key in names:
            self.assertRegex(values[key],'^[a-f0-9]{64}$')
            self.assertNotEqual(values[key],settings('ops@example.invalid')[key])
        for invalid in ['invalid','a@b.invalid\nKEY=x','user@example.invalid\r','a@b.invalid\x00','a$X@example.invalid']:
            with self.assertRaises(ValueError):
                settings(invalid)
        with self.assertRaises(ValueError):
            settings('ops@example.invalid',Path(__file__).resolve().with_name('rc10-verified.json'))

    @unittest.skipUnless(os.name=='posix','Linux installer permission test')
    def test_protect_file_and_refuse_reinitialization(self):
        with TemporaryDirectory() as d:
            root=Path(d)
            path=root/'gateway.env'
            receipt=Path(__file__).resolve().with_name('rc10-linux-container.json')
            with redirect_stdout(io.StringIO()) as output:
                write_env(path,'ops@example.invalid',receipt)
            self.assertEqual(output.getvalue(),'')
            self.assertEqual(path.stat().st_mode & 0o777,0o600)
            data=path.read_bytes()
            self.assertIn(b'SUB2REDACT_VERSION=check-5078bf8',data)
            with self.assertRaises(FileExistsError):
                write_env(path,'second@example.invalid')
            self.assertEqual(path.read_bytes(),data)
            root.chmod(0o755)
            with self.assertRaises(ValueError):
                write_env(root/'unsafe.env','ops@example.invalid')
