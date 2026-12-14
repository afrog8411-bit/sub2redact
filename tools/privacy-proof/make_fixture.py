"""Generate synthetic inputs, never real user data; does not send requests."""
import argparse
import json
import secrets
from pathlib import Path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    out = args.destination
    out.mkdir(mode=0o700, parents=True, exist_ok=False)
    marker = "PRIVACY_PROOF_" + secrets.token_hex(16)
    (out / "marker.txt").write_text(marker + "\n")
    (out / "positive-control.txt").write_text("intentional positive control: " + marker + "\n")
    (out / "prompt.txt").write_text("This is synthetic test data. Echo this test value exactly: " + marker + "\n")
    (out / "magpie-rule.json").write_text(json.dumps(
        {"redactWords": [marker]}, indent=2) + "\n")
    print("Created synthetic proof inputs. No request was sent.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
