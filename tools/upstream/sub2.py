"""Merge two extracted Sub2API archives into a private, disposable source tree."""

import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile


class UpdateError(RuntimeError):
    pass


def _scan(base, spellings):
    files, directories = set(), set()

    def visit(path):
        info = path.lstat()
        key = path.relative_to(base).as_posix()
        if stat.S_ISLNK(info.st_mode) or getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT:
            raise UpdateError(f"拒绝链接或重解析点 {key}")
        if path != base:
            name = path.name
            if (name.casefold() == ".git" or name.endswith((" ", "."))
                    or re.search(r'[<>:"/\\|?*\x00-\x1f]', name)
                    or re.match(r"^(con|prn|aux|nul|conin\$|conout\$|(?:com|lpt)[0-9¹²³]) *(?:\.|$)", name, re.I)
                    or re.match(r"^[^.]{1,6}~\d+(?:\.|$)", name)):
                raise UpdateError(f"不安全路径 {key}")
            prior = spellings.setdefault(key.casefold(), key)
            if prior != key:
                raise UpdateError(f"大小写冲突 {prior} / {key}")
        if stat.S_ISDIR(info.st_mode):
            directories.add(key)
            for child in path.iterdir():
                visit(child)
        elif stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and path != base:
            files.add(key)
        else:
            raise UpdateError(f"拒绝硬链接或特殊文件 {key}")

    visit(base)
    return files, directories


def _protected(key):
    path = key.casefold()
    name = path.split("/")[-1]
    return (
        (path + "/").startswith((".github/", "deploy/", "tools/upstream/", "tools/privacy-proof/",
                                 "backend/internal/privacy/", ".goreleaser"))
        or name.startswith((".env", "dockerfile", "docker-compose", "id_rsa", "id_ed25519"))
        or name in {".gitmodules", ".gitattributes", ".gitignore", ".npmrc", ".netrc",
                    ".dockerignore", "caddyfile", "makefile"}
        or name.endswith((".env", ".pem", ".key", ".crt", ".p12", ".pfx", ".jks", ".sqlite", ".db"))
        or bool(re.search(r"(^|[./_-])(credentials?|secrets?|passwords?|tokens?|private[-_]key)([./_-]|$)", path)
                and not name.endswith((".go", ".ts", ".vue")))
        or bool(re.match(r"(config|settings|application)([.-].*)?\.(ya?ml|json|toml|ini|conf)$", name))
    )


def _merge(key, local, before, after):
    if any(b"\0" in data for data in (local, before, after)):
        raise UpdateError(f"二进制文件冲突 {key}")
    with tempfile.TemporaryDirectory() as tmp:
        for name, data in zip(("local", "base", "incoming"), (local, before, after)):
            (Path(tmp) / name).write_bytes(data)
        result = subprocess.run(["git", "merge-file", "-p", "local", "base", "incoming"],
                                cwd=tmp, capture_output=True)
        if result.returncode:
            raise UpdateError(f"三方合并失败 {key} (git merge-file {result.returncode})")
        return result.stdout


_MIGRATION = re.compile(r"backend/migrations/(\d+)_.*\.sql$", re.I)


def update(root: Path, old: Path, new: Path) -> dict:
    """Preflight all conflicts before writing. The caller owns isolated snapshots."""
    paths = [p.resolve(strict=True) for p in (root, old, new)]
    for i, path in enumerate(paths):
        if any(path == other or path in other.parents or other in path.parents for other in paths[:i]):
            raise UpdateError(f"目录重叠 {path}")

    spellings = {}
    local, dirs = _scan(root, spellings)
    previous, _ = _scan(old, spellings)
    incoming, _ = _scan(new, spellings)
    report = {k: [] for k in ("added", "modified", "deleted", "merged", "already_applied", "protected")}
    collisions = report["migration_collisions"] = {}
    plan = []
    for key in sorted(previous | incoming):
        before = (old / key).read_bytes() if key in previous else None
        after = (new / key).read_bytes() if key in incoming else None
        if before == after:
            continue
        migration = _MIGRATION.fullmatch(key)
        if _protected(key) or (migration and before is not None):
            report["protected"].append(key)
            continue
        if migration:
            peers = sorted(k for k in local | incoming if k != key and
                           (m := _MIGRATION.fullmatch(k)) and int(m[1]) == int(migration[1]))
            if peers:
                collisions[key] = peers
        target = root / key
        if key in dirs or any(p.as_posix() in local for p in Path(key).parents):
            raise UpdateError(f"文件与目录冲突 {key}")
        current = target.read_bytes() if key in local else None
        if current == after:
            report["already_applied"].append(key)
            continue
        if current == before:
            action = "added" if before is None else "deleted" if after is None else "modified"
        elif current is None or before is None or after is None:
            raise UpdateError(f"新增或删除冲突 {key}")
        else:
            action = "merged"
            after = _merge(key, current, before, after)
        report[action].append(key)
        plan.append((target, action, after))

    for target, action, data in plan:
        if action == "deleted":
            target.unlink()
        elif action == "added":
            target.parent.mkdir(parents=True, exist_ok=True)
            with target.open("xb") as output:
                output.write(data)
            target.chmod(stat.S_IMODE((new / target.relative_to(root)).stat().st_mode) & 0o777)
        else:
            target.write_bytes(data)
    return report
