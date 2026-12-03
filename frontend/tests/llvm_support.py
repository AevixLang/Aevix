"""LLVM object-code arguments shared by native test harnesses."""

import sys


def llc_object_args(tool, ir, obj):
    args = [tool, "-filetype=obj"]
    if sys.platform.startswith("linux"):
        # Linux clang links PIE by default. LLVM's default object is not PIC.
        args.append("-relocation-model=pic")
    return [*args, ir, "-o", obj]
