// Paired reference for Aevix Report with a fixed default configuration.
#include <inttypes.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

enum { MAX_ROWS = 1000000, MAX_LINE = 4096, MAX_GROUPS = 256, MAX_NAME = 48, TABLE_SIZE = 512 };

struct group {
    char name[MAX_NAME + 1];
    uint32_t count;
    int64_t total;
};

static int fail(const char *message, uint32_t line) {
    if (line != 0) {
        fprintf(stderr, "report: line %" PRIu32 ": %s\n", line, message);
    } else {
        fprintf(stderr, "report: %s\n", message);
    }
    return 2;
}

/* Allow one extra byte only when it proves to be CR preceding LF. */
static int read_row(FILE *input, unsigned char *buf, size_t *length) {
    size_t n = 0;
    int c;
    while ((c = getc(input)) != EOF && c != '\n') {
        if (n == MAX_LINE + 1) return -1;
        buf[n++] = (unsigned char)c;
    }
    if (c == EOF && ferror(input)) return -2;
    if (c == EOF && n == 0) return 0;
    if (c == '\n' && n > 0 && buf[n - 1] == '\r') --n;
    if (n > MAX_LINE) return -1;
    *length = n;
    return 1;
}

static int slug_byte(unsigned char c) {
    return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
           (c >= '0' && c <= '9') || c == '-' || c == '_';
}

static int32_t cents(const unsigned char *s, size_t n, int *ok) {
    *ok = 0;
    if (n == 0) return 0;
    const int negative = s[0] == '-';
    size_t i = (size_t)negative;
    if (i == n) return 0;
    uint32_t magnitude = 0;
    const uint32_t cap = (uint32_t)INT32_MAX + (uint32_t)negative;
    for (; i < n; ++i) {
        if (s[i] < '0' || s[i] > '9') return 0;
        const uint32_t digit = s[i] - '0';
        if (magnitude > (cap - digit) / 10u) return 0;
        magnitude = magnitude * 10u + digit;
    }
    *ok = 1;
    return negative ? (int32_t)(-(int64_t)magnitude) : (int32_t)magnitude;
}

int main(int argc, char **argv) {
    if (argc != 2) return fail("usage: report-c <input.tsv>", 0);
    FILE *input = fopen(argv[1], "rb");
    if (!input) return fail("cannot open input", 0);

    unsigned char row[MAX_LINE + 1];
    struct group groups[MAX_GROUPS] = {0};
    unsigned slots[TABLE_SIZE] = {0};
    unsigned group_count = 0;
    uint32_t rows = 0, line = 0;
    const char *error = NULL;
    size_t len;
    int state;
    while ((state = read_row(input, row, &len)) != 0) {
        ++line;
        if (line > MAX_ROWS) { error = "row limit exceeded"; break; }
        if (state == -1) { error = "line size limit exceeded"; break; }
        if (state == -2) { error = "cannot read input"; break; }
        if (len == 0) continue;

        const unsigned char *tab = memchr(row, '\t', len);
        const size_t key_len = tab ? (size_t)(tab - row) : 0;
        if (key_len == 0 || key_len > MAX_NAME) {
            error = "expected an ASCII category and signed i32 cents"; break;
        }
        uint32_t hash = UINT32_C(2166136261);
        for (size_t j = 0; j < key_len; ++j) {
            if (!slug_byte(row[j])) {
                error = "expected an ASCII category and signed i32 cents"; break;
            }
            hash = (hash ^ row[j]) * UINT32_C(16777619);
        }
        if (error) break;
        int valid;
        const int32_t amount = cents(tab + 1, len - key_len - 1u, &valid);
        if (!valid) { error = "expected an ASCII category and signed i32 cents"; break; }

        unsigned slot = hash & (TABLE_SIZE - 1u);
        while (slots[slot] &&
            (strncmp(groups[slots[slot] - 1u].name, (const char *)row, key_len) != 0 ||
             groups[slots[slot] - 1u].name[key_len] != '\0')) {
            slot = (slot + 1u) & (TABLE_SIZE - 1u);
        }
        if (!slots[slot]) {
            if (group_count == MAX_GROUPS) { error = "category count limit exceeded"; break; }
            memcpy(groups[group_count].name, row, key_len);
            slots[slot] = ++group_count;
        }
        struct group *group = &groups[slots[slot] - 1u];
        ++group->count;
        group->total += amount; /* MAX_ROWS * INT32_MAX fits i64. */
        ++rows;
    }

    const int close_result = fclose(input);
    if (error) return fail(error, line);
    if (close_result != 0) return fail("cannot close input", 0);

    printf("{\"rows\":%" PRIu32 ",\"groups\":[", rows);
    for (unsigned j = 0; j < group_count; ++j) {
        const struct group *group = &groups[j];
        printf("%s{\"category\":\"%s\",\"count\":%" PRIu32 ",\"total_cents\":%" PRId64 "}",
               j ? "," : "", group->name, group->count, group->total);
    }
    puts("]}");
    if (fflush(stdout) != 0 || ferror(stdout)) return fail("cannot write completed report", 0);
    return 0;
}
