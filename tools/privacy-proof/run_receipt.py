"""Run the pinned local Magpie smoke tests and write scoped frontend evidence."""
import argparse
import datetime
import hashlib
import json
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PIN = "b670e0e983d0cc4a9769055c7b23d9eb7ac40b24b3c0b8e87edea39096f6a91c"


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("binary", type=Path)
    p.add_argument("--output", required=True, type=Path)
    a = p.parse_args()
    with a.binary.open("rb") as binary:
        if hashlib.file_digest(binary, "sha256").hexdigest() != PIN:
            p.error("binary checksum does not match the recorded official linux-amd64 artifact")
    subprocess.run(["python3", str(ROOT / "deploy/magpie-privacy/smoke.py"),
                    str(a.binary.resolve())], check=True, timeout=120)
    report = json.loads((ROOT / "tools/privacy-proof/evidence-template.json").read_text())
    report["run_at_utc"] = datetime.datetime.now(datetime.timezone.utc).isoformat()
    report["software"]["magpie_version"] = "0.1.6462"
    report["software"]["magpie_binary_sha256"] = PIN
    report["software"]["sub2api_commit"] = subprocess.check_output(
        ["git", "-C", str(ROOT), "rev-parse", "HEAD"], text=True).strip()
    policy = ROOT / "deploy/magpie-privacy/settings.json"
    report["software"]["nonsecret_policy_digest"] = hashlib.sha256(policy.read_bytes()).hexdigest()
    report["egress"] = {
        "status": "passed",
        "observation_point": "loopback_mock_chat_completions",
        "cases": ["chat_json", "chat_sse", "responses_to_chat", "messages_to_chat",
                  "tool_result_chat", "explicit_block_no_egress"],
    }
    tmp = a.output.with_suffix(".tmp")
    tmp.write_text(json.dumps(report, indent=2) + "\n")
    tmp.replace(a.output)


if __name__ == "__main__":
    main()
