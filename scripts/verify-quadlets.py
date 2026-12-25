#!/usr/bin/env python3
"""Standalone static security auditor for rendered Booeluo Quadlet directories."""

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "lib"))
from booeluo.verify import verify_rendered_dir


def main() -> int:
    if len(sys.argv) < 2:
        print("usage: verify-quadlets.py <rendered-dir> [--allow-non-loopback-ingress]", file=sys.stderr)
        return 2
    allow_non_lb = "--allow-non-loopback-ingress" in sys.argv[2:]
    errs = verify_rendered_dir(Path(sys.argv[1]), allow_non_loopback_ingress=allow_non_lb)
    if errs:
        for e in errs:
            print(f"FAIL: {e}", file=sys.stderr)
        return 1
    print(f"OK: {sys.argv[1]} passed all Rootless Podman security baseline checks")
    return 0


raise SystemExit(main())
