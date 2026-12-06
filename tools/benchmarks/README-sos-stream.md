# SOS on a binary file-processing workload

```sh
python3 tools/benchmarks/sos_stream.py --aevix ./aevix --rows 3000000
```

The same sensor file is passed to the normal and SOS builds. Each 4-byte
record contributes two weighted measurements to an eight-channel
scratch window. The application reads bounded chunks and rejects an
incomplete record. An independent Python checksum and the exact error
result are verified before using the timing. The report counts arena
allocation sites in the function's raw and optimized LLVM IR. Wall time
includes input I/O and startup, not the build or the reference calculation.
Repeat measurements; they describe this workload and hardware, not all code.
