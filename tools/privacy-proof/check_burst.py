"""Independent latency gate for the 26-round model burst test."""
from pathlib import Path
import re
import sys


def check(text):
    samples = re.findall(r'HTTP (200|503) n=(\d+) p50=\S+ p95=([0-9.]+)(ns|µs|ms|s) p99=\S+', text)
    if (len(samples) != 2 or {r[0] for r in samples} != {'200', '503'} or
            sum(int(r[1]) for r in samples) != 104 or any(int(r[1]) == 0 for r in samples) or
            '--- PASS: TestPrivacyModelBurst (' not in text or 'FAIL' in text or
            not re.search(r'(?m)^ok\s+\S+/internal/server/middleware\s+', text)):
        raise ValueError('incomplete burst evidence')
    _, count, value, unit = next(r for r in samples if r[0] == '200')
    seconds = float(value) * {'s': 1, 'ms': .001, 'µs': 1e-6, 'ns': 1e-9}[unit]
    if not 0 < seconds <= 1.5:
        raise ValueError(f'latency target missed, P95 {seconds:.4f}s, accepted {count}/104')
    return f'latency target met, P95 {seconds:.4f}s, accepted {count}/104'


if __name__ == '__main__':
    try:
        print(check(Path(sys.argv[1]).read_text(encoding='utf8')))
    except ValueError as error:
        raise SystemExit(str(error)) from None
