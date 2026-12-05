"""The bounded TSV package passes its own native Aevix manifest tests."""

from pathlib import Path
import shutil
import subprocess

ROOT = Path(__file__).resolve().parents[2]


def test_bounded_tsv_package(tmp_path):
    project = tmp_path / "table format пример"
    shutil.copytree(ROOT / "examples" / "table-format", project)
    result = subprocess.run([ROOT / "aevix", "test"], cwd=project,
                            capture_output=True, text=True, timeout=30)
    assert result.returncode == 0, (result.stdout, result.stderr)
