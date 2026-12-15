"""Exercise the Linux deployment controller without contacting a service."""
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

import handoff as h


@unittest.skipUnless(sys.platform.startswith('linux'), "Linux controller")
class SwitchTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        self.link = root / 'current'
        self.old, self.new = root / 'old', root / 'new'
        for binary in (self.old, self.new):
            binary.write_bytes(binary.name.encode())
            binary.chmod(0o700)
        self.link.symlink_to(self.old)
        self.running = self.old
        self.paused = False
        self.active = 0
        self.stage = 'after'
        self.reject = set()

        def control(_, op='status'):
            if op != 'status':
                self.paused = op == 'pause'
            return dict(paused=self.paused, active=self.active, streams=0, target_port=8080)

        def ready(port, sha):
            self.assertEqual(sha, h.digest(self.running))
            if self.running in self.reject:
                self.reject.remove(self.running)
                raise h.Failure('unhealthy')

            return {'image_ocr_available':self.running==self.old}

        def snapshot(*args):
            return dict(stage=self.stage, migrations={}, tables={})

        for obj, attr, fn in [(h,'control',control),(h,'ready',ready),
                              (h.audit,'snapshot',snapshot),(h.audit,'verify',lambda a,b: True)]:
            mock = patch.object(obj,attr,fn)
            mock.start()
            self.addCleanup(mock.stop)

    def confirm(self, path):
        self.assertEqual(self.running, path)

    def stopped(self):
        return self.running is None

    def start(self):
        self.assertTrue(self.paused and self.stopped())
        self.running = self.link.resolve()
        self.stage = 'after'

    def stop(self):
        self.assertTrue(self.paused)
        self.running = None

    def deploy(self, sha=None, **kw):
        return h.switch(self.link,self.new,sha or h.digest(self.new),None,self,None,**kw)

    def test_unverified_artifact_never_pauses(self):
        with self.assertRaisesRegex(h.Failure,'SHA'):
            self.deploy('0'*64)
        self.assertFalse(self.paused)
        self.confirm(self.old)

    def test_first_failure_stays_closed(self):
        self.stage = 'before'
        self.reject.add(self.new)
        with self.assertRaisesRegex(h.Failure,'remains paused'):
            self.deploy(first=True)
        self.assertTrue(self.paused and self.stopped())

    def test_ocr_cannot_be_downgraded(self):
        snapshot=dict(stage='after',migrations={h.audit.OCR_MIGRATION:'hash'},tables={})
        with patch.object(h.audit,'snapshot',return_value=snapshot), patch.object(h.audit,'read',return_value=False):
            with self.assertRaisesRegex(h.Failure,'restored'):
                self.deploy()
        self.confirm(self.old)
        self.assertFalse(self.paused)

    def test_verified_rollback(self):
        self.reject.add(self.new)
        with self.assertRaisesRegex(h.Failure,'restored'):
            self.deploy()
        self.confirm(self.old)
        self.assertFalse(self.paused)

    def test_audit_failure_on_both_stays_closed(self):
        with patch.object(h.audit,'verify',side_effect=ValueError('data changed')):
            with self.assertRaises(ValueError):
                self.deploy()
        self.assertTrue(self.paused)

    def test_timeout_retains_old(self):
        self.active = 1
        with self.assertRaisesRegex(h.Failure,'deadline'):
            self.deploy(drain=0)
        self.confirm(self.old)
        self.assertFalse(self.paused)

    def test_no_parallel_switch(self):
        self.paused = True
        with self.assertRaisesRegex(h.Failure,'already paused'):
            self.deploy()
        self.assertTrue(self.paused)
        self.confirm(self.old)
