"""Replay the selected Magpie source files in an isolated candidate checkout."""

import difflib
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tempfile


TARGET = Path("backend/internal/privacy/magpie")
META = Path("tools/upstream/magpie")
NOTICES = {"LICENSE", "THIRD_PARTY_NOTICES"}
IMPORT = b'"github.com/yetone/magpie/'
LOCAL = b'"github.com/Wei-Shaw/sub2api/internal/privacy/magpie/'


def _read(base, name):
    path = base / name
    if not path.is_file() or path.resolve() != base.resolve() / name:
        raise ValueError(f"Missing or redirected Magpie file: {path}")
    return path.read_bytes().replace(b"\r\n", b"\n")


def _mapped(name, data):
    return data.replace(IMPORT, LOCAL) if name.endswith(".go") else data


def _eligible(name):
    if name in NOTICES:
        return True
    if not re.fullmatch(r"internal/(?:[\w.-]+/)*[\w.-]+", name) or ".." in name.split("/"):
        return False
    if name.startswith("internal/ppocr/"):
        return name.endswith((".go", ".s")) and not name.endswith("_test.go")
    return name.endswith((".go", ".s", ".txt"))


def _sha(data):
    return hashlib.sha256(data).hexdigest()


def _diff(name, original, adapted):
    if original == adapted:
        return b""
    path = name.encode()
    lines = difflib.diff_bytes(
        difflib.unified_diff, original.splitlines(True), adapted.splitlines(True),
        b"a/" + path, b"b/" + path,
    )
    return b"".join(line if line.endswith(b"\n") else line + b"\n\\ No newline at end of file\n"
                    for line in lines)


def _replay(files, patch):
    if not patch:
        return files.copy()
    with tempfile.TemporaryDirectory() as tmp:
        stage = Path(tmp)
        for name, data in files.items():
            path = stage / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
        result = subprocess.run(
            ["git", "apply", "--whitespace=nowarn", "-"], cwd=stage,
            input=patch, capture_output=True, check=False,
        )
        if result.returncode:
            raise ValueError("Magpie patch conflict: " + result.stderr.decode(errors="replace"))
        return {name: _read(stage, name) for name in files}


def _snapshot(source, names):
    return {name: _read(source, name) for name in sorted(names)}


def _map_files(files):
    return {name: _mapped(name, data) for name, data in files.items()}


def _metadata(original, local):
    for name in NOTICES:
        if local[name] != original[name]:
            raise ValueError(f"Must retain original Magpie {name}")
    mapped = _map_files(original)
    patch = b"".join(_diff(name, data, local[name]) for name, data in mapped.items())
    if _replay(mapped, patch) != local:
        raise ValueError("Magpie patch did not reproduce local files")
    manifest = {
        "patch_sha256": _sha(patch),
        "files": {name: _sha(data) for name, data in original.items()},
    }
    return {"manifest.json": (json.dumps(manifest, indent=2) + "\n").encode(),
            "compat.patch": patch}


def _save(root, metadata):
    directory = root / META
    directory.mkdir(parents=True, exist_ok=True)
    for name, data in metadata.items():
        (directory / name).write_bytes(data)


def refresh(root: Path, source: Path):
    """Explicitly record reviewed local changes and shared files, including PP-OCR."""
    target = root / TARGET
    names = NOTICES.copy()
    if (root / META / "manifest.json").exists():
        # A deleted file is a migration decision, never an implicit deselection.
        previous = json.loads(_read(root / META, "manifest.json"))["files"]
        if not all(map(_eligible, previous)):
            raise ValueError("Invalid Magpie file selection")
        names.update(previous)
    for path in (target / "internal").rglob("*"):
        name = path.relative_to(target).as_posix()
        if _eligible(name) and (source / name).is_file():
            names.add(name)
    original = _snapshot(source, names)
    local = _snapshot(target, names)
    _save(root, _metadata(original, local))
    return {"selected": len(names), "patched": sorted(
        name for name in names if local[name] != _mapped(name, original[name])
    )}


def _verified(root, source):
    manifest = json.loads(_read(root / META, "manifest.json"))
    patch = _read(root / META, "compat.patch")
    files = manifest["files"]
    if not NOTICES.issubset(files) or not all(map(_eligible, files)):
        raise ValueError("Invalid Magpie file selection")
    if _sha(patch) != manifest["patch_sha256"]:
        raise ValueError("Magpie patch changed without refresh")
    original = _snapshot(source, files)
    for name, data in original.items():
        if _sha(data) != files[name]:
            raise ValueError(f"Magpie baseline mismatch: {name}")
    local = _replay(_map_files(original), patch)
    for name, data in local.items():
        if name in NOTICES and data != original[name]:
            raise ValueError(f"Must retain original Magpie {name}")
        if data != _read(root / TARGET, name):
            raise ValueError(f"Local Magpie changes need review: {name}")
    return original, local, patch


def verify(root: Path, source: Path):
    """Check the pinned source, compatibility patch and every selected local file."""
    original, _, _ = _verified(root, source)
    return {"selected": len(original)}


def _inventory(source):
    return {p.relative_to(source).as_posix() for p in source.rglob("*")
            if ".git" not in p.relative_to(source).parts and p.is_file()}


def update(root: Path, old: Path, new: Path, *, added=None):
    """Update an isolated candidate only. Never auto-select new upstream files."""
    original, before, patch = _verified(root, old)
    latest = _snapshot(new, original)
    if added is None:
        added = sorted(_inventory(new) - _inventory(old))
    notices = sorted(name for name in NOTICES if original[name] != latest[name])
    folders={Path(name).parent.as_posix() for name in original if name not in NOTICES}
    review = [f"New unselected upstream file: {name}" for name in added
              if Path(name).parent.as_posix() in folders and not name.endswith('_test.go')]
    review.extend(f"Upstream notice changed: {name}" for name in notices)
    after = _replay(_map_files(latest), patch)
    metadata = _metadata(latest, after)
    changed = [name for name in after if before[name] != after[name]]
    for name in changed:
        (root / TARGET / name).write_bytes(after[name])
    _save(root, metadata)
    verify(root, new)
    return {"selected": len(latest), "changed": changed, "added_unselected": added,
            "notices_changed": notices, "review_required": bool(review), "review": review}
