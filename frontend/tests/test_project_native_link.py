"""Link C objects into real project-mode executables without linker flags."""
from pathlib import Path
import subprocess
import sys

import pytest

ROOT = Path(__file__).resolve().parents[2]
CLI = ROOT / "aevix"

pytestmark = pytest.mark.skipif(sys.platform not in ("darwin", "linux"), reason="POSIX native linking")


def command(root, *args):
    return subprocess.run(args, cwd=root, capture_output=True, text=True, timeout=60)


def checked(root, *args):
    result = command(root, *args)
    assert result.returncode == 0, (args, result.stderr)
    return result


def make_project(tmp_path):
    (tmp_path / "main.aev").write_text("print 42;\n")
    (tmp_path / "native init.c").write_text(
        '#include <stdio.h>\n'
        'extern int native_value(void);\n'
        '__attribute__((constructor)) static void startup(void) {\n'
        '    printf("native:%d\\n", native_value());\n'
        '}\n',
    )
    (tmp_path / "value.c").write_text("int native_value(void) { return 73; }\n")
    checked(tmp_path, "clang", "-c", "native init.c", "-o", "native init.o")
    checked(tmp_path, "clang", "-c", "value.c", "-o", "value.o")
    checked(tmp_path, "ar", "rcs", "libvalue.a", "value.o")
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "native_demo"\nversion = "1.0.0"\n'
        '[build]\nlink_files = [\n  "native init.o",\n  "libvalue.a",\n]\n'
        '[test]\nfiles = ["main.aev"]\n',
    )


def test_native_objects_link_in_project_build_run_test(tmp_path):
    make_project(tmp_path)
    for args in [(CLI, "run"), (CLI, "test")]:
        result = checked(tmp_path, *args)
        assert result.stdout == "native:73\n42\n"
    checked(tmp_path, CLI, "build", "-o", "joined app")
    assert checked(tmp_path, tmp_path / "joined app").stdout == "native:73\n42\n"
    p = checked(tmp_path, CLI, "run", "main.aev")
    assert p.stdout == "42\n"

    previous = (tmp_path / "joined app").read_bytes()
    (tmp_path / "libvalue.a").unlink()
    result = command(tmp_path, CLI, "build", "-o", "joined app")
    assert result.returncode != 0
    assert 'native link input "libvalue.a"' in result.stderr
    assert (tmp_path / "joined app").read_bytes() == previous


@pytest.mark.parametrize(("path", "expected"), [
    ("../outside.o", "project-relative"),
    ("flags.rsp", "project-relative"),
    ("fake.o", "relocatable"),
    ("thin.a", "thin archives"),
    ("escape.o", "outside the project"),
])
def test_bad_native_link_inputs_are_rejected(tmp_path, path, expected):
    project = tmp_path / "project"
    project.mkdir()
    (project / "main.aev").write_text("print 1;")
    (tmp_path / "outside.o").write_bytes(b"outside")
    (project / "escape.o").symlink_to(tmp_path / "outside.o")
    (project / "fake.o").write_bytes(b"invalid object type")
    (project / "thin.a").write_bytes(b"!<thin>\n")
    (project / "aevix.toml").write_text(f'[build]\nlink_files = ["{path}"]\n')
    result = command(project, CLI, "run")
    assert result.returncode != 0
    assert path in result.stderr and expected in result.stderr
    assert result.stdout == ""


def test_native_input_cannot_be_overwritten_through_directory_alias(tmp_path):
    make_project(tmp_path)
    (tmp_path / "alias").symlink_to(tmp_path)
    original = (tmp_path / "native init.o").read_bytes()
    result = command(tmp_path, CLI, "build", "-o", "alias/native init.o")
    assert result.returncode != 0
    assert "would overwrite native link input" in result.stderr
    assert (tmp_path / "native init.o").read_bytes() == original


def test_native_signatures_apply_to_project_check_and_run(tmp_path):
    import json

    (tmp_path / "main.aev").write_text("emit_result(calc_sum(to_i32(2), to_i64(40)));\n")
    (tmp_path / "calc.c").write_text(
        "#include <stdint.h>\n"
        "#include <inttypes.h>\n"
        "#include <stdio.h>\n"
        "int64_t calc_sum(int32_t a, int64_t b) { return a + b; }\n"
        'void emit_result(int64_t value) { printf("%" PRId64 "\\n", value); }\n'
    )
    checked(tmp_path, "clang", "-c", "calc.c", "-o", "calc.o")
    checked(tmp_path, "ar", "rcs", "libcalc.a", "calc.o")
    (tmp_path / "aevix.toml").write_text(
        '[package]\nname = "native_calls"\nversion = "1.0.0"\n'
        '[build]\nlink_files = ["libcalc.a"]\n'
        '[native]\ncalc_sum = "i64(i32, i64)"\nemit_result = "void(i64)"\n'
    )

    checked(tmp_path, CLI, "check")
    report = checked(tmp_path, CLI, "check", "--format", "json")
    assert json.loads(report.stdout)["diagnostics"] == []
    assert checked(tmp_path, CLI, "run").stdout == "42\n"
    separate = command(tmp_path, CLI, "check", "main.aev", "--format", "json")
    assert separate.returncode != 0
    assert json.loads(separate.stdout)["diagnostics"]


def test_unresolved_native_symbol_is_distinct_from_missing_input(tmp_path):
    make_project(tmp_path)
    checked(tmp_path, CLI, "build", "-o", "saved-app")
    previous = (tmp_path / "saved-app").read_bytes()
    with (tmp_path / "aevix.toml").open("a") as manifest:
        manifest.write('[native]\nmissing_score = "i64()"\n')
    (tmp_path / "main.aev").write_text("print missing_score();\n")
    unresolved = command(tmp_path, CLI, "build", "-o", "saved-app")
    assert unresolved.returncode != 0
    assert "unresolved native symbol" in unresolved.stderr
    assert "missing_score" in unresolved.stderr
    assert (tmp_path / "saved-app").read_bytes() == previous

    (tmp_path / "libvalue.a").unlink()
    missing = command(tmp_path, CLI, "build", "-o", "saved-app")
    assert missing.returncode != 0
    assert 'native link input "libvalue.a"' in missing.stderr
    assert "unresolved native symbol" not in missing.stderr
    assert (tmp_path / "saved-app").read_bytes() == previous
