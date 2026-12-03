#include <errno.h>
#include <inttypes.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

int main(int argc, char **argv) {
    if (argc != 2) {
        return 2;
    }
    char *end;
    errno = 0;
    long n = strtol(argv[1], &end, 10);
    if (errno || *end != '\0' || n < 1 || n > 100000000) {
        return 2;
    }
    int64_t x = 17;
    int64_t sum = 0;
    for (long i = 0; i < n; ++i) {
        x = (x * INT64_C(48271)) % INT64_C(2147483647);
        sum += x;
    }
    printf("%" PRId64 "\n", sum);
    return 0;
}
