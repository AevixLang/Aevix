#include <stdint.h>

int64_t sample_score(int32_t sample, double scale) {
    return (int64_t)((double)sample * scale);
}
