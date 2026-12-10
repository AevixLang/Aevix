#!/usr/bin/env bash

set -euo pipefail
cd "$(dirname "$0")/.."
report_dir="${1:-${TMPDIR:-/tmp}/aevix-checks}"
mkdir -p "$report_dir"
report_dir="$(cd "$report_dir" && pwd)"

set -x
uname -s -m
python3 --version
go version
cmake --version
llvm-config --version
clang --version

python3 bootstrap.py
test -x backend/build/aevix-frontend
test -x backend/build/aevix-sema
test -x backend/build/aevix-backend
test -f backend/build/runtime.o
test -x aevix-pm

./aevix run examples/quick_start.aev | tee "$report_dir/quick-start.log"
test "$(tail -n 1 "$report_dir/quick-start.log")" = 42

printf 'print missing_binding;\n' > "$report_dir/invalid.aev"
if ./aevix build "$report_dir/invalid.aev" > "$report_dir/invalid.log" 2>&1; then
    printf 'Expected semantic analysis to reject invalid.aev\n' >&2
    exit 1
fi
cat "$report_dir/invalid.log"
grep -F 'undefined variable' "$report_dir/invalid.log"
grep -F 'sema stage failed' "$report_dir/invalid.log"

python3 examples/acceptance/test_projects.py --aevix ./aevix --aevix-pm ./aevix-pm \
    | tee "$report_dir/projects.log"

python3 examples/acceptance/test_join.py --aevix ./aevix --aevix-pm ./aevix-pm \
    | tee "$report_dir/join-project.log"

python3 examples/acceptance/test_calibration.py --aevix ./aevix | tee "$report_dir/calibration-project.log"

python3 examples/acceptance/test_report.py --aevix ./aevix --aevix-pm ./aevix-pm     | tee "$report_dir/report-project.log"

python3 examples/acceptance/test_catalog.py --aevix ./aevix --aevix-pm ./aevix-pm --stress | tee "$report_dir/catalog-project.log"

python3 examples/aevix-backup/test_backup.py --aevix ./aevix | tee "$report_dir/backup-project.log"

./aevix selftest -q frontend/tests --junitxml="$report_dir/selftest.xml"
python3 - "$report_dir/selftest.xml" <<'PY'
import sys
from xml.etree import ElementTree

report = ElementTree.parse(sys.argv[1])
cases = report.findall(".//testcase")
skipped = [case.get("name") for case in cases if case.find("skipped") is not None]
if skipped or not cases:
    sys.exit(f"Expected a nonempty suite without skips. Skipped: {skipped}")
PY

(
    cd tools
    go test ./...
    go vet ./...
)
