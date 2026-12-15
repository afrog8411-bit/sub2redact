import json
from pathlib import Path
import shutil
import tempfile
import unittest

if __package__:
    from . import vendor
else:
    import vendor


FILE = "internal/redact/run.go"


def write(base, name, data):
    path = base / name
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)


class VendorTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        base = Path(temp.name)
        self.old = base / "old"
        self.new = base / "new"
        self.root = base / "candidate"
        self.local = self.root / vendor.TARGET
        self.src = b'package redact\nimport "github.com/yetone/magpie/internal/lazyre"\n'
        self.src += b"// upstream\n" + b"// one\n// two\n// three\n// four\n// five\n"
        write(self.old, FILE, self.src)
        for name in vendor.NOTICES:
            write(self.old, name, name.encode())
        shutil.copytree(self.old, self.new)
        shutil.copytree(self.old, self.local)
        adapted = self.src.replace(vendor.IMPORT, vendor.LOCAL).replace(b"upstream", b"local")
        write(self.local, FILE, adapted)
        write(self.local, "internal/redact/extra.go", b"local only")
        vendor.refresh(self.root, self.old)

    def test_upgrade_preserves_adapter_and_reports_review(self):
        write(self.new, FILE, self.src + b"// upstream addition\n")
        write(self.new, "LICENSE", b"new license")
        extra = "internal/redact/extra.go"
        write(self.new, extra, b"incoming")
        report = vendor.update(self.root, self.old, self.new)
        self.assertTrue(report["review_required"])
        self.assertEqual(report["added_unselected"], [extra])
        self.assertEqual(report["notices_changed"], ["LICENSE"])
        self.assertEqual((self.local / extra).read_bytes(), b"local only")
        self.assertEqual((self.local / "LICENSE").read_bytes(), b"new license")
        data = (self.local / FILE).read_bytes()
        self.assertIn(vendor.LOCAL, data)
        self.assertIn(b"// local", data)
        self.assertTrue(data.endswith(b"// upstream addition\n"))
        vendor.verify(self.root, self.new)
        self.assertFalse(vendor.update(self.root, self.new, self.new)["review_required"])

    def test_conflict_leaves_candidate_intact(self):
        write(self.new, FILE, self.src.replace(b"upstream", b"changed"))
        write(self.new, "LICENSE", b"changed")
        with self.assertRaisesRegex(ValueError, "conflict"):
            vendor.update(self.root, self.old, self.new)
        vendor.verify(self.root, self.old)

    def test_never_overwrites_local_drift(self):
        write(self.local, FILE, b"hand edits")
        with self.assertRaisesRegex(ValueError, "Local Magpie"):
            vendor.update(self.root, self.old, self.new)
        self.assertEqual((self.local / FILE).read_bytes(), b"hand edits")
        vendor.refresh(self.root, self.old)
        vendor.verify(self.root, self.old)

    def test_missing_source_or_wrong_baseline(self):
        (self.new / FILE).unlink()
        with self.assertRaisesRegex(ValueError, "Missing"):
            vendor.update(self.root, self.old, self.new)
        write(self.old, FILE, b"different")
        with self.assertRaisesRegex(ValueError, "baseline"):
            vendor.verify(self.root, self.old)

    def test_refresh_does_not_patch_notices(self):
        write(self.local, "THIRD_PARTY_NOTICES", b"edited")
        with self.assertRaisesRegex(ValueError, "THIRD_PARTY_NOTICES"):
            vendor.refresh(self.root, self.old)

    def test_ppocr_selection(self):
        for name in ("run.go", "kern.s", "run_test.go", "data.txt"):
            for base in (self.local, self.old):
                write(base, "internal/ppocr/" + name, b"example")
        vendor.refresh(self.root, self.old)
        manifest = json.loads((self.root / vendor.META / "manifest.json").read_bytes())
        selected = {n for n in manifest["files"] if n.startswith("internal/ppocr/")}
        self.assertEqual(selected, {"internal/ppocr/run.go", "internal/ppocr/kern.s", "internal/ppocr/run_test.go"})

    def test_refresh_cannot_silently_drop_selected_file(self):
        (self.local / FILE).unlink()
        with self.assertRaisesRegex(ValueError, "Missing"):
            vendor.refresh(self.root, self.old)

    def test_patch_integrity(self):
        write(self.root / vendor.META, "compat.patch", b"")
        with self.assertRaisesRegex(ValueError, "patch changed"):
            vendor.verify(self.root, self.old)


if __name__ == "__main__":
    unittest.main()
