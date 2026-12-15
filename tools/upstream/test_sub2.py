import json
from pathlib import Path
import tempfile
import unittest

if __package__:
    from . import sub2
else:
    import sub2


class UpdateTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.trees = [Path(tmp.name) / name for name in ("local", "old", "new")]
        for tree in self.trees:
            tree.mkdir()
        self.local, self.old, self.new = self.trees

    def put(self, name, *values):
        for base, value in zip(self.trees, values):
            if value is not None:
                path = base / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(value)

    def test_merge(self):
        self.put("a.go", b"local\nb\nc\n", b"a\nb\nc\n", b"a\nb\nnew\n")
        self.put("gone", b"x", b"x", None)
        self.put("nested/add", None, None, b"\0new")
        self.put("bin", b"x", b"x", b"\0")
        self.put("mine", b"custom", None, None)
        self.put("same", b"same", None, b"same")
        report = sub2.update(*self.trees)
        json.dumps(report)
        self.assertEqual(report["merged"], ["a.go"])
        self.assertEqual(report["already_applied"], ["same"])
        self.assertEqual((self.local / "a.go").read_bytes(), b"local\nb\nnew\n")
        self.assertFalse((self.local / "gone").exists())
        self.assertEqual((self.local / "mine").read_bytes(), b"custom")
        self.assertEqual((self.local / "nested/add").read_bytes(), b"\0new")
        self.assertEqual((self.local / "bin").read_bytes(), b"\0")

    def test_conflicts_before_writes(self):
        self.put("a", b"a", b"a", b"updated")
        for local, old, new in [(b"local", b"base", b"new"), (b"local", None, b"add"),
                                (None, b"a", b"b"), (b"local", b"a", None), (b"\0", b"a", b"b")]:
            with self.subTest(local=local, old=old, new=new):
                for tree in self.trees:
                    (tree / "z").unlink(missing_ok=True)
                self.put("z", local, old, new)
                with self.assertRaisesRegex(sub2.UpdateError, "z"):
                    sub2.update(*self.trees)
                self.assertEqual((self.local / "a").read_bytes(), b"a")

    def test_protected_and_migrations(self):
        protected = [".github/workflows/ci.yml", "deploy/docker-compose.yml", ".env.local",
                     "app/key.pem", "backend/internal/privacy/a.go", "tools/upstream/sub2.py",
                     "config.yaml", "backend/migrations/001_existing.sql"]
        for key in protected:
            self.put(key, b"a", b"a", b"new")
        custom = "backend/migrations/254_privacy.sql"
        official = "backend/migrations/254_official.sql"
        self.put(custom, b"custom", None, None)
        self.put(official, None, None, b"official")
        report = sub2.update(*self.trees)
        self.assertEqual(report["protected"], sorted(protected))
        for key in protected:
            self.assertEqual((self.local / key).read_bytes(), b"a")
        self.assertEqual(report["migration_collisions"], {official: [custom]})
        self.assertEqual((self.local / custom).read_bytes(), b"custom")
        self.assertEqual((self.local / official).read_bytes(), b"official")

    def test_boundary(self):
        with self.assertRaises(sub2.UpdateError):
            sub2.update(self.local, self.local, self.new)
        self.put(".git/config", None, None, b"x")
        with self.assertRaisesRegex(sub2.UpdateError, "git"):
            sub2.update(*self.trees)

    def test_path_conflict(self):
        self.put("foo", b"x", None, None)
        self.put("foo/bar", None, None, b"x")
        with self.assertRaisesRegex(sub2.UpdateError, "foo/bar"):
            sub2.update(*self.trees)

    def test_symlink(self):
        try:
            (self.new / "escape").symlink_to(self.old, target_is_directory=True)
        except OSError as exc:
            self.skipTest(str(exc))
        with self.assertRaisesRegex(sub2.UpdateError, "escape"):
            sub2.update(*self.trees)

    def test_hardlink(self):
        self.put("outside", None, b"x", None)
        (self.local / "escape").hardlink_to(self.old / "outside")
        with self.assertRaisesRegex(sub2.UpdateError, "escape"):
            sub2.update(*self.trees)


if __name__ == "__main__":
    unittest.main()
