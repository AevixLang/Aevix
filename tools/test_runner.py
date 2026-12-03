#!/usr/bin/env python3
"""Stream pytest results and propagate its process status."""

import subprocess
import sys


def main():
    return subprocess.call(
        [sys.executable, "-m", "pytest", "-v", "--tb=short", *sys.argv[1:]]
    )


if __name__ == "__main__":
    sys.exit(main())
