#include <errno.h>
#include <inttypes.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

static int read_value(const char *text, long max) {
    char *end;
    errno = 0;
    long n = strtol(text, &end, 10);
    return errno || *end != '\0' || n < 1 || n > max ? 0 : (int)n;
}

int main(int argc, char **argv) {
    if (argc != 3) {
        return 2;
    }
    int n = read_value(argv[1], 100000);
    int width = read_value(argv[2], 32768);
    if (!n || !width) {
        return 2;
    }
    int64_t sum = 0;
    for (int batch = 0; batch < n; ++batch) {
        int32_t *data = calloc((size_t)width, sizeof(*data));
        if (!data) {
            return 3;
        }
        for (int j = 0; j < width; ++j) {
            data[j] = (batch * 17 + j * 2017) % 1000003;
        }
        for (int j = 0; j < width; ++j) {
            int at = (j * 33 + batch) % width;
            sum += data[at];
        }
        free(data);
    }
    printf("%" PRId64 "\n", sum);
    return 0;
}
