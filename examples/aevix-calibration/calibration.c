#include <stdint.h>

// Apply a fixed-point linear calibration to a 12-bit ADC reading.
// Invalid readings or coefficients are reported as -1.
int32_t calibrate_adc(int32_t sample, int32_t gain_ppm, int32_t offset_mv) {
    if (sample < 0 || sample > 4095 ||
        gain_ppm < 0 || gain_ppm > 2000000 ||
        offset_mv < -6600 || offset_mv > 6600) {
        return -1;
    }
    const int64_t denominator = INT64_C(4095) * 1000000;
    const int64_t numerator = (int64_t)sample * 3300 * gain_ppm;
    const int64_t result = (numerator + denominator / 2) / denominator + offset_mv;
    return result < 0 ? 0 : (result > 6600 ? 6600 : (int32_t)result);
}
