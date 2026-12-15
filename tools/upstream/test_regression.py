import io
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

if __package__:
    from . import regression
else:
    import regression


class RegressionTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.backend = self.root / "backend"
        self.backend.mkdir()
        (self.backend / "sample.go").write_bytes(b"package sample")

    def test_archive_is_scoped(self):
        for name in (".env", "private.key", ".credentials.json"):
            (self.backend / name).write_bytes(b"excluded")
        stream = io.BytesIO()
        regression._archive(self.root, stream)
        with tarfile.open(fileobj=stream) as archive:
            self.assertEqual(archive.getnames(), ["backend/sample.go"])
            self.assertEqual(archive.getmembers()[0].mode, 0o444)
        (self.root / ".git").mkdir()
        self.assertFalse(regression.run(self.root)["passed"])

    def test_missing_docker(self):
        with patch.object(regression.shutil, "which", return_value=None):
            self.assertFalse(regression.run(self.root)["passed"])

    @patch.object(regression, "_docker", return_value=["docker"])
    def test_container(self, _):
        with patch.object(subprocess, "run", return_value=subprocess.CompletedProcess([], 1, b"failure")) as invoke:
            report = regression.run(self.root)
            self.assertFalse(report["passed"])
            self.assertFalse(report["frontend_passed"])
            args = invoke.call_args.args[0]
            for flag in ("--network=none", "--cap-drop=ALL", "--read-only", "--pull=never"):
                self.assertIn(flag, args)
            for prefix in ("--cpus=", "--pids-limit=", "--memory="):
                self.assertTrue(any(item.startswith(prefix) for item in args))
            self.assertNotIn("docker.sock", str(args))
            self.assertNotIn(str(self.root), str(args))
            self.assertIn("./internal/privacy/...", args[-1])
            self.assertIn("./internal/server/routes", args[-1])

    @patch.object(regression, "_docker", return_value=["docker"])
    def test_timeout_removes_only_own_container(self, _):
        with patch.object(subprocess, "run", side_effect=[subprocess.TimeoutExpired([], 1), None]) as invoke:
            self.assertFalse(regression.run(self.root)["passed"])
            create, cleanup = invoke.call_args_list
            args = create.args[0]
            self.assertEqual(cleanup.args[0], ["docker", "rm", "-f", args[args.index("--name") + 1]])
