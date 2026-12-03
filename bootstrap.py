"""Build the Aevix compiler and CLI in the checkout."""

import argparse
import platform
import shutil
import subprocess
import sys
from pathlib import Path


ROOT = Path(__file__).resolve().parent
TOOLS = ("aevix", "aevix-pm")
WINDOWS = platform.system() == "Windows"


def run(command, cwd=ROOT):
    print(f"+ {' '.join(map(str, command))}", flush=True)
    subprocess.run(command, cwd=cwd, check=True)


def build_cmake(source, build):
    run(["cmake", "-S", source, "-B", build, "-DCMAKE_BUILD_TYPE=Release"])
    run(["cmake", "--build", build, "--config", "Release"])


def install_cli_links():
    """Expose the CLI on PATH without overwriting existing installations."""
    bin_dir = Path.home() / ".local" / "bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    for name in TOOLS:
        link = bin_dir / name
        target = ROOT / name
        if link.is_symlink() and link.resolve() == target:
            continue
        if link.exists() or link.is_symlink():
            raise FileExistsError(f"Cannot install over {link}")
    for name in TOOLS:
        link = bin_dir / name
        if not link.is_symlink():
            link.symlink_to(ROOT / name)
    print(f"Installed CLI links in {bin_dir}. Add that directory to PATH.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--install-cli",
        action="store_true",
        help="symlink the executables into ~/.local/bin on Unix",
    )
    args = parser.parse_args()
    if args.install_cli and WINDOWS:
        parser.error("--install-cli is available only on Unix")

    for tool in ("cmake", "go", "clang", "opt", "llc"):
        if shutil.which(tool):
            continue
        if (
            tool in ("opt", "llc")
            and platform.system() == "Darwin"
            and (Path("/opt/homebrew/opt/llvm/bin") / tool).is_file()
        ):
            continue
        parser.exit(1, f"Required tool {tool} was not found on PATH.\n")

    env_dir = ROOT / "venv"
    python = env_dir / ("Scripts/python.exe" if WINDOWS else "bin/python")
    suffix = ".exe" if WINDOWS else ""
    frontend_build = ROOT / "frontend/cpp/build"
    backend_build = ROOT / "backend/build"
    try:
        if not python.is_file():
            run([sys.executable, "-m", "venv", env_dir])
        run([python, "-m", "pip", "install", "-r", "frontend/requirements.txt"])
        build_cmake(ROOT / "backend", backend_build)
        build_cmake(ROOT / "frontend/cpp", frontend_build)
        frontend_name = f"aevix-frontend{suffix}"
        frontend = frontend_build / frontend_name
        if not frontend.is_file():
            frontend = frontend_build / "Release" / frontend_name
        shutil.copy2(frontend, backend_build / frontend_name)
        for name in TOOLS:
            run(
                ["go", "build", "-o", ROOT / f"{name}{suffix}", f"./cmd/{name}"],
                cwd=ROOT / "tools",
            )
        if args.install_cli:
            install_cli_links()
    except (OSError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"Bootstrap failed: {error}\n")

    print(f"Aevix is ready. Run `./aevix{suffix} run examples/quick_start.aev`.")


if __name__ == "__main__":
    main()
