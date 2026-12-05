#!/bin/sh
set -eu
cd "$(dirname "$0")"
"${CC:-cc}" -std=c17 -Wall -Wextra -Werror -O2 -c calibration.c -o calibration.o
"${AR:-ar}" rcs libcalibration.a calibration.o
