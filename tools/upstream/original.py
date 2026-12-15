"""Run only reviewed, pinned Magpie tests against the adapted rule sources."""
import json
from pathlib import Path
import subprocess
import tempfile

import sync
import vendor


def main():
    root=sync.ROOT
    pin=sync.validate(json.loads((root/sync.LOCK).read_bytes()))["magpie"]
    cache=Path(sync.git(root,"rev-parse","--absolute-git-dir").decode().strip())/"upstream-sync"
    with tempfile.TemporaryDirectory(prefix="s2-original-") as folder:
        source=Path(folder)/"magpie"
        sync.export(sync.fetch(cache,"magpie",pin),pin["commit"],source)
        vendor.verify(root,source)
        # Retain the upstream tests and package layout, with no upstream
        # init scripts or generated files from a developer workstation.
        for path in (root/vendor.TARGET/"internal/redact").glob("*.go"):
            if path.name.endswith("_test.go"):
                continue
            target=source/"internal/redact"/path.name
            target.write_bytes(path.read_bytes().replace(vendor.LOCAL,vendor.IMPORT))
        print("Magpie",pin["tag"],"original rule test files:",
              len(list((source/"internal/redact").glob("*_test.go"))),flush=True)
        subprocess.run(["go","test","-mod=readonly","-count=1","-timeout=6m",
                        "./internal/redact"],cwd=source,check=True,timeout=600)


if __name__=="__main__":
    main()
