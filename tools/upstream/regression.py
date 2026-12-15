"""Offline regression checks for disposable, tracked-only candidate snapshots."""
from pathlib import Path
import shutil
import stat
import subprocess
import tarfile
import tempfile
import uuid

GO = "golang:1.27.5-alpine"
SCRIPT = """set -o pipefail
cd /tmp
tar xf -
cd backend
go test -mod=readonly -vet=off -count=1 ./internal/privacy/... ./internal/privstats ./internal/privproof 2>&1 | tail -c 8192
go test -mod=readonly -vet=off -count=1 -run 'Privacy|Protected' ./internal/handler ./internal/server/routes 2>&1 | tail -c 8192
"""


def _docker():
    binary = shutil.which("docker")
    if not binary:
        raise FileNotFoundError("Docker unavailable")
    if binary.lower().endswith(".cmd"):
        return ["wsl.exe", "-d", "AssetPiValidation", "-u", "root", "--exec", "docker"]
    return [binary]


def _archive(root, stream):
    if (root / ".git").exists():
        raise ValueError("expected a disposable snapshot without .git")
    with tarfile.open(fileobj=stream, mode="w") as archive:
        def visit(path):
            info = path.lstat()
            if stat.S_ISLNK(info.st_mode) or getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT:
                raise ValueError("unsafe candidate link")
            if path.name.startswith(".") or path.name == "node_modules":
                return
            if stat.S_ISDIR(info.st_mode):
                for child in path.iterdir():
                    visit(child)
            elif not stat.S_ISREG(info.st_mode):
                raise ValueError("unsafe candidate entry")
            elif path.suffix in {".go", ".s", ".sql", ".json", ".txt"} or path.name in {"go.sum", "go.mod", "VERSION"}:
                entry = tarfile.TarInfo(path.relative_to(root).as_posix())
                entry.size = info.st_size
                entry.mode = 0o444
                with path.open("rb") as source:
                    archive.addfile(entry, source)
        visit(root / "backend")
    stream.seek(0)


def _passed_packages(output):
    return [line.split()[1] for line in output.decode("utf-8", "replace").splitlines()
            if line.startswith("ok  ") and len(line.split()) >= 3 and "[no tests" not in line]


def run(root: Path) -> dict:
    report = {"passed": False, "frontend_passed": False, "frontend": "需复核，缺少离线 Linux Vitest 依赖"}
    try:
        docker = _docker()
        name = "upstream-regression-" + uuid.uuid4().hex
        cache = Path.home() / "go/pkg/mod/cache/download"
        proxy = str(cache)
        if docker[0] == "wsl.exe":
            proxy = "/mnt/" + cache.drive[0].lower() + cache.as_posix()[2:]
        args = docker + [
            "run", "--name", name, "--rm", "--log-driver=none", "--pull=never", "-i", "--network=none",
            "--cap-drop=ALL", "--security-opt=no-new-privileges", "--memory=1800m",
            "--cpus=2", "--pids-limit=256", "--read-only", "--mount=type=volume,dst=/tmp",
            "--user=65534:65534", f"--mount=type=bind,src={proxy},dst=/proxy,readonly",
            "-e", "HOME=/tmp", "-e", "GOPATH=/tmp/gopath", "-e", "GOTOOLCHAIN=local",
            "-e", "GOPROXY=file:///proxy", "-e", "CGO_ENABLED=0", "-e", "GOMAXPROCS=2", "-e", "GOMEMLIMIT=900MiB",
            GO, "timeout", "-k", "5", "1170", "sh", "-ec", SCRIPT,
        ]
        with tempfile.TemporaryFile() as stream:
            _archive(root, stream)
            try:
                result = subprocess.run(args, stdin=stream, stdout=subprocess.PIPE,
                                        stderr=subprocess.STDOUT, timeout=1200)
            except subprocess.TimeoutExpired as exc:
                report["packages"] = _passed_packages(exc.output or b"")
                subprocess.run(docker + ["rm", "-f", name], capture_output=True, timeout=15)
                report["error"] = "Docker timeout"
                return report
            packages = _passed_packages(result.stdout)
            complete = all(any(package.endswith("/internal/" + name) for package in packages)
                           for name in ("privacy", "privstats", "privproof", "handler", "server/routes"))
            report.update(passed=result.returncode == 0 and complete, packages=packages, code=result.returncode,
                          output=result.stdout[-3000:].decode("utf-8", "replace"))
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        report["error"] = type(exc).__name__
    return report
