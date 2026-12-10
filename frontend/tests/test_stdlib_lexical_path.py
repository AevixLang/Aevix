"""Path helpers are byte-wise POSIX operations, not filesystem validation."""
from pathlib import Path
import os
import subprocess

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = Path(os.environ.get("AEVIX_TEST_CLI", ROOT / "aevix"))

SOURCE = '''
import "std:path" as path;
func inspect(value: string) {
    print path.path_is_absolute(value), "[" + path.path_parent(value) + "]",
        "[" + path.path_basename(value) + "]";
}
inspect("");
inspect("/");
inspect("///");
inspect("a");
inspect("a/");
inspect("/a");
inspect("/a//b/");
inspect("a//b///c");
inspect("a/../b");
inspect("каталог/файл");
inspect("C:\\file");
print path.path_join("/base", "/replacement");
'''
EXPECTED = (
    "false [.] []\ntrue [/] [/]\ntrue [/] [/]\nfalse [.] [a]\n"
    "false [.] [a]\ntrue [/] [a]\ntrue [/a] [b]\nfalse [a//b] [c]\n"
    "false [a/..] [b]\nfalse [каталог] [файл]\nfalse [.] [C:\\file]\n/replacement\n"
).encode()

@pytest.mark.parametrize("sos", [False, True])
def test_lexical_path(tmp_path, sos):
    (tmp_path / "main.aev").write_text(SOURCE)
    (tmp_path / "aevix.toml").write_text('[build]\nentry = "main.aev"\n')
    exe = tmp_path / "run"
    p = subprocess.run([CLI, "build", "-o", exe, *(["--sos"] if sos else [])],
                       cwd=tmp_path, capture_output=True, timeout=60)
    assert p.returncode == 0, p.stderr
    p = subprocess.run([exe], capture_output=True, timeout=5)
    assert (p.returncode, p.stdout, p.stderr) == (0, EXPECTED, b"")
