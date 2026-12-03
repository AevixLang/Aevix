"""
Golden corpus integration test.

Every corpus/*.aev paired with corpus/*.golden is part of a living output
contract: the full pipeline (frontend -> sema -> backend -> LLVM -> clang -> run,
with no arguments and empty stdin) must produce stdout identical to the
.golden file.

Regenerating goldens (only after an intentional, verified output change):
    venv/bin/python tools/gen_golden.py
"""
from llvm_support import llc_object_args
import glob
import os
import shutil
import subprocess
import tempfile

ROOT = os.path.join(os.path.dirname(__file__), "..", "..")
NATIVE_FRONTEND = os.path.join(ROOT, "backend", "build", "aevix-frontend" + (".exe" if os.name == "nt" else ""))
FRONTEND_DIR = os.path.join(ROOT, "frontend")
BACKEND_BIN = os.path.join(ROOT, "backend", "build", "aevix-backend")
SEMA_BIN = os.path.join(ROOT, "backend", "build", "aevix-sema")
RUNTIME_OBJ = os.path.join(ROOT, "backend", "build", "runtime.o")
LLC = shutil.which("llc") or "/opt/homebrew/opt/llvm/bin/llc"
OPT = shutil.which("opt") or "/opt/homebrew/opt/llvm/bin/opt"
CORPUS = os.path.join(os.path.dirname(__file__), "corpus")


def _golden_pairs():
    pairs = []
    for src in sorted(glob.glob(os.path.join(CORPUS, "*.aev"))):
        golden = src[:-4] + ".golden"
        if os.path.exists(golden):
            pairs.append((src, golden))
    return pairs


def test_corpus_has_goldens():
    assert _golden_pairs(), "corpus/*.aev without *.golden"


def test_corpus_output_matches_goldens():
    pairs = _golden_pairs()
    assert pairs
    for src, golden in pairs:
        name = os.path.basename(src)
        with open(golden) as fh:
            expected = fh.read().splitlines()
        workdir = tempfile.mkdtemp(prefix="aevix-golden-")
        try:
            _assert_matches(src, name, expected, workdir)
        finally:
            shutil.rmtree(workdir, ignore_errors=True)


def _assert_matches(src, name, expected, workdir):
    ast_json = os.path.join(workdir, "ast.json")
    fe = subprocess.run(
        [NATIVE_FRONTEND, src, "-o", ast_json],
        cwd=FRONTEND_DIR, capture_output=True, text=True,
    )
    assert fe.returncode == 0, f"{name}: frontend failed: {fe.stderr}"
    sema = subprocess.run(
        [SEMA_BIN, ast_json, src],
        cwd=workdir, capture_output=True, text=True,
    )
    assert sema.returncode == 0, f"{name}: sema failed: {sema.stderr}"
    be = subprocess.run(
        [BACKEND_BIN, ast_json],
        cwd=workdir, capture_output=True, text=True,
    )
    assert be.returncode == 0, f"{name}: backend failed: {be.stderr}"
    ir = os.path.join(workdir, "out.ll")
    with open(ir, "w") as fh:
        fh.write(be.stdout)
    opt_ll = os.path.join(workdir, "out.opt.ll")
    oc = subprocess.run([OPT, "-passes=default<O2>", "-S", ir, "-o", opt_ll],
                        capture_output=True, text=True)
    assert oc.returncode == 0, f"{name}: opt failed: {oc.stderr}"
    obj = os.path.join(workdir, "out.o")
    lc = subprocess.run(llc_object_args(LLC, opt_ll, obj),
                        capture_output=True, text=True)
    assert lc.returncode == 0, f"{name}: llc failed: {lc.stderr}"
    exe = os.path.join(workdir, "prog")
    cl = subprocess.run(["clang", obj, RUNTIME_OBJ, "-lm", "-o", exe],
                        capture_output=True, text=True)
    assert cl.returncode == 0, f"{name}: link failed: {cl.stderr}"
    run = subprocess.run([exe], cwd=workdir, stdin=subprocess.DEVNULL,
                         capture_output=True, text=True)
    assert run.returncode == 0, f"{name}: exited {run.returncode}: {run.stderr}"
    assert run.stdout.splitlines() == expected, f"{name}: output mismatch"