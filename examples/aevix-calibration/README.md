# Aevix calibration

Process 12-bit ADC readings into calibrated millivolts. The C module applies
a gain specified in parts per million, rounds to the nearest millivolt,
adds an offset, and clamps to the output range. It reports invalid inputs
as -1. Aevix calls it through the explicit scalar signature in aevix.toml.

On a supported macOS or Linux machine with the C toolchain and Aevix installed:

    sh prepare.sh
    aevix check
    aevix run

The archive is built locally, not shipped as a precompiled dependency. The
example exercises zero, rounding, saturation, and invalid input handling.
