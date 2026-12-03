"""Compile two projects that consume the same verified directory-registry package."""
import os
from pathlib import Path
import shutil
import subprocess


ROOT = Path(__file__).resolve().parents[2]


def checked(argv, directory, env):
    p = subprocess.run(
        [str(arg) for arg in argv],
        cwd=directory,
        env=env,
        text=True,
        capture_output=True,
        timeout=120,
    )
    assert p.returncode == 0, p.stdout + p.stderr
    return p.stdout


def test_published_library_two_consumers_and_offline_restore(tmp_path):
    pm = tmp_path / "aevix-pm"
    env = os.environ.copy()
    env["AEVIX_CACHE_DIR"] = str(tmp_path / "cache")
    aevix = Path(env.get("AEVIX_TEST_NATIVE_CLI", ROOT / "aevix"))
    checked(["go", "build", "-o", pm, "./cmd/aevix-pm"], ROOT / "tools", env)
    registry = tmp_path / "registry"

    def package(name, contents):
        directory = tmp_path / name
        directory.mkdir()
        (directory / "aevix.toml").write_text(
            f'[package]\nname = "{name}"\nversion = "1.0.0"\n', encoding="utf-8"
        )
        (directory / "lib.aev").write_text(contents, encoding="utf-8")
        return directory

    numbers = package("numbers", "func base(): int { return 40; }\n")
    checked([pm, "publish", "--registry", registry], numbers, env)
    report = package(
        "report",
        'import "numbers:lib";\nfunc total(): int { return base() + 2; }\n',
    )
    checked([pm, "add", "numbers", "--registry", registry], report, env)
    (report / ".secrets.aev").write_text("excluded", encoding="utf-8")
    (report / "private.pem").write_text("excluded", encoding="utf-8")
    checked([pm, "publish", "--registry", registry], report, env)
    published = registry / "report" / "versions" / "1.0.0"
    assert sorted(p.name for p in published.iterdir()) == ["aevix.toml", "lib.aev"]
    second_publish = subprocess.run(
        [pm, "publish", "--registry", registry],
        cwd=report,
        env=env,
        text=True,
        capture_output=True,
        timeout=30,
    )
    assert second_publish.returncode != 0 and "already published" in second_publish.stderr
    assert (published / "lib.aev").read_bytes() == (report / "lib.aev").read_bytes()

    consumers = [tmp_path / "consumer-a", tmp_path / "consumer-b"]
    for directory in consumers:
        directory.mkdir()
        checked([pm, "init", directory.name], directory, env)
        for dependency in ("report", "numbers"):
            checked([pm, "add", dependency, "--registry", registry], directory, env)
        manifest = directory / "aevix.toml"
        lock = directory / "aevix.lock"
        frozen = manifest.read_bytes(), lock.read_bytes()
        checked([pm, "install", "--locked"], directory, env)
        assert frozen == (manifest.read_bytes(), lock.read_bytes())
        (directory / "main.aev").write_text(
            'import "report:lib";\nprint total();\n', encoding="utf-8"
        )
        assert checked([aevix, "run", "main.aev"], directory, env) == "42\n"
        shutil.rmtree(directory / "lib")

    # Take the registry offline entirely: both clean package trees must be
    # reconstructed from the same verified cache and root lock.
    registry.rename(tmp_path / "unavailable")
    for directory in consumers:
        checked([pm, "install", "--locked", "--offline"], directory, env)
        assert checked([aevix, "run", "main.aev"], directory, env) == "42\n"
