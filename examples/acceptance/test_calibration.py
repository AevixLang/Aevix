"""Verify C-backed sensor calibration through a source or installed Aevix CLI."""

import argparse
import json
from pathlib import Path
import shutil
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--aevix", required=True, type=Path)
    args = parser.parse_args()
    tool = args.aevix.resolve()
    source = Path(__file__).resolve().parents[1] / "aevix-calibration"
    with tempfile.TemporaryDirectory(prefix="aevix-calibration-") as tmp:
        project = Path(tmp) / "project"
        shutil.copytree(source, project, ignore=shutil.ignore_patterns("*.o", "*.a"))

        def run(*cmd):
            result = subprocess.run(
                cmd, cwd=project, text=True, capture_output=True, timeout=90
            )
            if result.returncode:
                raise RuntimeError(f"{cmd}: {result.stderr}")
            return result.stdout

        run("sh", "prepare.sh")
        assert json.loads(run(tool, "check", "--format", "json"))["diagnostics"] == []
        # Independently calculated results for the fixtures in main.aev.
        expected = "0\n1650\n1017\n6600\n-1\n-1\n-1\n"
        assert run(tool, "run") == expected
        for mode in ("debug", "release"):
            run(tool, "build", "--mode", mode, "-o", "calibration-demo")
            assert run(project / "calibration-demo") == expected
    print("Aevix C calibration acceptance passed")


if __name__ == "__main__":
    main()
