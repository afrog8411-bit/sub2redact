"""Check an isolated run's exported artifacts; never prints fixture values."""
import argparse
import gzip
import json
import re
from pathlib import Path

SCOPES = ("magpie", "sub2api", "reverse_proxy", "postgres_export", "redis_export", "backup_export")
LIMIT = 64 << 20
TOKEN = re.compile(rb"PRIVACY_PROOF_[0-9a-f]{32}\Z")


def scan(path, marker):
    if path.is_symlink() or not path.is_file():
        raise ValueError("not a regular file")
    if path.suffix == ".gz" and path.with_suffix("").suffix not in {".txt", ".log", ".sql", ".json", ".jsonl", ".csv"}:
        raise ValueError("unsupported compressed format")
    if path.suffix not in {".txt", ".log", ".sql", ".json", ".jsonl", ".csv", ".gz"}:
        raise ValueError("unsupported format")
    read = gzip.open if path.suffix == ".gz" else open
    with read(path, "rb") as stream:
        data = stream.read(LIMIT + 1)
    if len(data) > LIMIT:
        raise ValueError("export too large; split or normalize")
    data.decode("utf-8")
    if b"\0" in data:
        raise ValueError("not normalized text")
    return marker in data


def verify(root, marker, control):
    scopes = {}
    try:
        positive_ok = scan(control, marker)
    except (OSError, ValueError, EOFError):
        positive_ok = False
    for name in SCOPES:
        directory = root / name
        hits = scanned = unsupported = 0
        if directory.is_dir() and not directory.is_symlink():
            for path in sorted(directory.iterdir()):
                try:
                    if path.resolve() == control.resolve():
                        raise ValueError("positive control mixed into evidence")
                    hits += scan(path, marker)
                    scanned += 1
                except (OSError, ValueError, EOFError):
                    unsupported += 1
        scopes[name] = {"files_scanned": scanned, "files_with_marker": hits,
                        "unreadable_or_unsupported": unsupported,
                        "status": "found" if hits else (
                            "incomplete" if unsupported or not scanned else "not_found")}
    statuses = {x["status"] for x in scopes.values()}
    overall = ("found" if "found" in statuses else "incomplete"
               if not positive_ok or "incomplete" in statuses else "not_found")
    return {"schema": "privacy-proof/retention-v1", "scope": "supplied synthetic-test exports only",
            "positive_control_detected": positive_ok, "result": overall, "surfaces": scopes}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("exports", type=Path)
    parser.add_argument("--marker-file", required=True, type=Path)
    parser.add_argument("--positive-control", required=True, type=Path)
    args = parser.parse_args()
    marker = args.marker_file.read_bytes().strip()
    if not TOKEN.fullmatch(marker):
        parser.error("expected a synthetic PRIVACY_PROOF_ marker plus 32 lowercase hex chars")
    if args.positive_control.resolve().is_relative_to(args.exports.resolve()):
        parser.error("positive control must be outside the evidence directory")
    report = verify(args.exports, marker, args.positive_control)
    print(json.dumps(report, indent=2))
    return {"not_found": 0, "found": 1, "incomplete": 2}[report["result"]]


if __name__ == "__main__":
    raise SystemExit(main())
