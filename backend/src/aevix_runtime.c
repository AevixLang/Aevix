/*
 * Aevix arena runtime: a chunked bump allocator backed by virtual memory.
 *
 * Chunks are mapped on demand, so the arena grows until the OS refuses the
 * mapping instead of hitting a fixed cap. Memory is never freed individually;
 * epoch blocks restore a (chunk, offset) checkpoint and release any chunks
 * opened after it.
 *
 * Compiled to runtime.o and linked into every Aevix binary (see CMakeLists;
 * frontend tests and the Go CLI pass it to clang alongside the llc output).
 */
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <math.h>
#include <errno.h>
#include <time.h>

#if defined(_WIN32)
#include <windows.h>
#else
#include <dirent.h>
#include <fcntl.h>
#include <sys/mman.h>
#include <sys/ioctl.h>
#include <poll.h>
#include <signal.h>
#include <termios.h>
#include <time.h>
#include <unistd.h>
#endif

#define ARENA_ALIGN 64u  /* cache-line alignment for L1 hot path */
#define ARENA_CHUNK (64u * 1024u * 1024u) /* commit granularity: 64 MiB */
#define ARENA_MAX_EPOCHS 4096

typedef struct arena_chunk {
    struct arena_chunk* previous;
    size_t capacity;
} arena_chunk;

_Static_assert(sizeof(arena_chunk) <= ARENA_ALIGN, "arena header exceeds its aligned slot");

typedef struct arena_frame {
    arena_chunk* chunk;
    size_t off;
    int64_t identity;
} arena_frame;

typedef struct arena_state {
    arena_chunk* cur_chunk;
    size_t cur_off;
    arena_frame frames[ARENA_MAX_EPOCHS];
    size_t frame_depth;
    int64_t last_epoch_identity;
} arena_state;

typedef struct arena_checkpoint {
    arena_state* owner;
    int32_t depth;
} arena_checkpoint;

/* The synchronous generated-code ABI remains bound to one root arena. */
static arena_state root_arena;

#if defined(_WIN32)
/* VirtualAlloc commits eagerly; Windows does not overcommit, so the arena is
 * limited by real RAM here rather than by virtual address space. */
static int reserve_chunk(size_t bytes, uint8_t** out) {
    uint8_t* p = (uint8_t*)VirtualAlloc(NULL, bytes, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    *out = p;
    return p != NULL;
}

static void release_chunk(arena_chunk* chunk) {
    VirtualFree(chunk, 0, MEM_RELEASE);
}
#else
static int reserve_chunk(size_t bytes, uint8_t** out) {
    void* p = mmap(NULL, bytes, PROT_READ | PROT_WRITE,
                   MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
    if (p == MAP_FAILED) {
        *out = NULL;
        return 0;
    }
    *out = (uint8_t*)p;
    return 1;
}

static void release_chunk(arena_chunk* chunk) {
    munmap(chunk, ARENA_ALIGN + chunk->capacity);
}
#endif

static void arena_oom(void) {
    fputs("arena out of memory\n", stderr);
    exit(1);
}

/* Makes sure the current chunk fits `need` more bytes, opening a new mapping
 * otherwise. Allocations never span chunk boundaries. */
static void ensure_capacity(arena_state* state, size_t need) {
    if (state->cur_chunk != NULL && state->cur_off + need <= state->cur_chunk->capacity) return;
    const size_t capacity = need > ARENA_CHUNK ? need : ARENA_CHUNK;
    uint8_t* memory = NULL;
    if (!reserve_chunk(ARENA_ALIGN + capacity, &memory)) arena_oom();
    arena_chunk* fresh = (arena_chunk*)memory;
    fresh->previous = state->cur_chunk;
    fresh->capacity = capacity;
    state->cur_chunk = fresh;
    state->cur_off = 0;
}

/* Internal compiler guard for integer /, %, and /= after coercion. */
void __aevix_invalid_integer_arithmetic(int32_t reason) {
    if (reason == 0) {
        fputs("integer division or remainder by zero\n", stderr);
    } else {
        fputs("signed integer division or remainder overflow\n", stderr);
    }
    exit(1);
}

/* Internal compiler guard for checked fixed-width conversions. */
void __aevix_invalid_numeric_conversion(void) {
    fputs("numeric conversion out of range\n", stderr);
    exit(1);
}

void __aevix_invalid_array_length(void) {
    fputs("invalid array length or allocation too large\n", stderr);
    exit(1);
}

static void* arena_alloc(arena_state* state, int32_t bytes) {
    if (bytes < 0) arena_oom();
    size_t need = (size_t)bytes;
    size_t aligned = (state->cur_off + (ARENA_ALIGN - 1)) & ~(ARENA_ALIGN - 1);
    state->cur_off = aligned;
    ensure_capacity(state, need);
    uint8_t* p = (uint8_t*)state->cur_chunk + ARENA_ALIGN + state->cur_off;
    state->cur_off += need;
    return p;
}

static arena_checkpoint arena_epoch_begin(arena_state* state) {
    if (state->cur_chunk == NULL) ensure_capacity(state, ARENA_CHUNK);
    if (state->frame_depth >= ARENA_MAX_EPOCHS || state->last_epoch_identity == INT64_MAX) arena_oom();
    state->frames[state->frame_depth].chunk = state->cur_chunk;
    state->frames[state->frame_depth].off = state->cur_off;
    state->frames[state->frame_depth].identity = ++state->last_epoch_identity;
    return (arena_checkpoint){state, (int32_t)++state->frame_depth};
}

/* Checkpoint depths and epoch identities are meaningful only in their
 * owning arena. Do not pass an epoch identity as a cross-arena capability. */
static int arena_epoch_end(arena_state* state, arena_checkpoint checkpoint) {
    const int32_t saved = checkpoint.depth;
    if (checkpoint.owner != state || saved <= 0 || (size_t)saved > state->frame_depth) return 0;
    state->frame_depth = (size_t)saved - 1;
    const arena_frame frame = state->frames[state->frame_depth];
    while (state->cur_chunk != frame.chunk) {
        arena_chunk* discarded = state->cur_chunk;
        state->cur_chunk = discarded->previous;
        release_chunk(discarded);
    }
    state->cur_off = frame.off;
    return 1;
}

/* A backing allocation belongs to a particular frame, not its reused depth.
 * Zero is reserved for allocations outside explicit epochs. */
static int64_t arena_epoch_id(const arena_state* state) {
    return state->frame_depth == 0 ? 0 : state->frames[state->frame_depth - 1].identity;
}

void* __aevix_alloc(int32_t bytes) {
    return arena_alloc(&root_arena, bytes);
}

int32_t __aevix_epoch_begin(void) {
    return arena_epoch_begin(&root_arena).depth;
}

void __aevix_epoch_end(int32_t saved) {
    if (!arena_epoch_end(&root_arena, (arena_checkpoint){&root_arena, saved})) arena_oom();
}

int64_t __aevix_arena_epoch_id(void) {
    return arena_epoch_id(&root_arena);
}

/* Content equality for string slices: returns 1 if both slices hold the same
 * bytes, 0 otherwise. Lengths are compared first, so mismatched sizes short-cut. */
int32_t __aevix_str_eq(const uint8_t* a, int32_t alen, const uint8_t* b, int32_t blen) {
    if (alen != blen) return 0;
    for (int32_t i = 0; i < alen; ++i) {
        if (a[i] != b[i]) return 0;
    }
    return 1;
}

/* Reads an entire file into arena memory. On failure (missing file, read
 * error) out_ptr/out_len are set to NULL/0, i.e. the caller sees "". */
void __aevix_read_file(const uint8_t* path, uint8_t** out_ptr, int32_t* out_len) {
    FILE* f = fopen((const char*)path, "rb");
    if (f == NULL) {
        *out_ptr = NULL;
        *out_len = 0;
        return;
    }
    if (fseek(f, 0, SEEK_END) != 0) {
        fclose(f);
        *out_ptr = NULL;
        *out_len = 0;
        return;
    }
    long sz = ftell(f);
    if (sz < 0 || (uintmax_t)sz > INT32_MAX || fseek(f, 0, SEEK_SET) != 0) {
        fclose(f);
        *out_ptr = NULL;
        *out_len = 0;
        return;
    }
    uint8_t* buf = sz > 0 ? (uint8_t*)__aevix_alloc((int32_t)sz) : NULL;
    size_t got = sz > 0 ? fread(buf, 1, (size_t)sz, f) : 0;
    int read_failed = ferror(f) || got != (size_t)sz;
    int close_failed = fclose(f) != 0;
    *out_ptr = read_failed || close_failed ? NULL : buf;
    *out_len = read_failed || close_failed ? 0 : (int32_t)got;
}

/* Writes a byte buffer to a file, truncating it first. Returns 1 on success,
 * 0 if the file could not be opened or the write was short. */
int32_t __aevix_write_file(const uint8_t* path, const uint8_t* data, int32_t len) {
    FILE* f = fopen((const char*)path, "wb");
    if (f == NULL) return 0;
    size_t w = len > 0 ? fwrite(data, 1, (size_t)len, f) : 0;
    int rc = fclose(f);
    if (rc != 0) return 0;
    return w == (size_t)len ? 1 : 0;
}

/* Stdio may buffer unread bytes even after a handle closes. A process that
 * has borrowed it does not switch back to direct fd reads. */
static int aevix_stdin_line_used;
#include "aevix_terminal_input.inc"

static int aevix_terminal_keys_owns_input(void) {
#if defined(_WIN32)
    return 0;
#else
    return aevix_raw_active != 0;
#endif
}

/* Reads one line from stdin (without the trailing newline) into the arena.
 * On EOF returns NULL/0, i.e. the caller sees "". */
void __aevix_read_line(uint8_t** out_ptr, int32_t* out_len) {
    if (aevix_terminal_keys_owns_input()) {
        *out_ptr = NULL;
        *out_len = 0;
        return;
    }
    aevix_stdin_line_used = 1;
    char* line = NULL;
    size_t cap = 0;
    ssize_t n = getline(&line, &cap, stdin);
    if (n < 0) {
        free(line);
        *out_ptr = NULL;
        *out_len = 0;
        return;
    }
    if (n > 0 && line[n - 1] == '\n') --n;
    if ((uintmax_t)n > INT32_MAX) {
        free(line);
        *out_ptr = NULL;
        *out_len = 0;
        return;
    }
    uint8_t* buf = n > 0 ? (uint8_t*)__aevix_alloc((int32_t)n) : NULL;
    if (n > 0) memcpy(buf, line, (size_t)n);
    free(line);
    *out_ptr = buf;
    *out_len = (int32_t)n;
}

/* Streams own FILE objects, not arena data; close explicitly. A handle is
 * never reused during a process, so stale handles cannot target a new file.
 * The current runtime (including the arena) is single-threaded. */
enum { FILE_OK, FILE_EOF, FILE_ERROR, FILE_LIMIT, FILE_MISSING, FILE_DENIED };
enum { FILE_READ = 1, FILE_WRITE = 2, FILE_SLOT_COUNT = 64 };
struct aevix_file_stream {
    FILE* file;
    int32_t handle;
    int status;
    int mode;
#if !defined(_WIN32)
    char* atomic_target; /* Non-null only for staged output. */
    int atomic_parent;
    char atomic_stage[64];
#endif
};
static struct aevix_file_stream file_slots[FILE_SLOT_COUNT];
static uint32_t next_file_handle = 1;

static struct aevix_file_stream* stream_by_handle(int32_t handle) {
    if (handle <= 0) return NULL;
    for (size_t i = 0; i < FILE_SLOT_COUNT; ++i) {
        if (file_slots[i].handle == handle) return &file_slots[i];
    }
    return NULL;
}

static int file_error_code(int error) {
    if (error == ENOENT || error == ENOTDIR) return FILE_MISSING;
    if (error == EACCES || error == EPERM) return FILE_DENIED;
    if (error == ENAMETOOLONG) return FILE_LIMIT;
    return FILE_ERROR;
}

static char* stream_name(const uint8_t* path, int32_t len) {
    if (!path || len <= 0 || memchr(path, 0, (size_t)len)) return NULL;
    char* name = malloc((size_t)len + 1);
    if (!name) return NULL;
    memcpy(name, path, (size_t)len);
    name[len] = '\0';
    return name;
}

static int32_t open_stream(const uint8_t* path, int32_t len, int mode) {
    size_t slot = 0;
    while (slot < FILE_SLOT_COUNT && file_slots[slot].file) ++slot;
    if (slot == FILE_SLOT_COUNT || next_file_handle > INT32_MAX) return -FILE_LIMIT;
    char* name = stream_name(path, len);
    if (!name) return -FILE_ERROR;
    FILE* f = fopen(name, mode == FILE_READ ? "rb" : "wb");
    int error = errno;
    free(name);
    if (!f) return -file_error_code(error);
    int32_t handle = (int32_t)next_file_handle++;
    file_slots[slot] = (struct aevix_file_stream){.file = f, .handle = handle, .status = FILE_OK, .mode = mode};
    return handle;
}

int32_t __aevix_file_open(const uint8_t* path, int32_t len) {
    int32_t handle = open_stream(path, len, FILE_READ);
    return handle > 0 ? handle : 0;
}

int32_t __aevix_file_open_checked(const uint8_t* path, int32_t len) {
    return open_stream(path, len, FILE_READ);
}

int32_t __aevix_file_create(const uint8_t* path, int32_t len) {
    int32_t handle = open_stream(path, len, FILE_WRITE);
    return handle > 0 ? handle : 0;
}

/* Borrow stdio's buffered stream so bytes buffered by input() are not lost. */
int32_t __aevix_file_stdin(void) {
    if (aevix_terminal_keys_owns_input()) return 0;
    size_t free_slot = FILE_SLOT_COUNT;
    for (size_t i = 0; i < FILE_SLOT_COUNT; ++i) {
        if (file_slots[i].file == stdin) return 0;
        if (!file_slots[i].file && free_slot == FILE_SLOT_COUNT) free_slot = i;
    }
    if (free_slot == FILE_SLOT_COUNT || next_file_handle > INT32_MAX) return 0;
    int32_t handle = (int32_t)next_file_handle++;
    file_slots[free_slot] = (struct aevix_file_stream){.file = stdin, .handle = handle, .status = FILE_OK, .mode = FILE_READ};
    aevix_stdin_line_used = 1;
    return handle;
}

#if !defined(_WIN32)
static int finish_atomic(struct aevix_file_stream* slot, int commit) {
    int clean = slot->status == FILE_OK && !ferror(slot->file);
    int closed = fclose(slot->file) == 0;
    int changed = commit && clean && closed
        && renameat(slot->atomic_parent, slot->atomic_stage,
                    slot->atomic_parent, slot->atomic_target) == 0;
    int removed = changed || unlinkat(slot->atomic_parent, slot->atomic_stage, 0) == 0;
    close(slot->atomic_parent);
    free(slot->atomic_target);
    *slot = (struct aevix_file_stream){0};
    return commit ? changed : closed && removed;
}

static void discard_atomic_streams(void) {
    for (size_t i = 0; i < FILE_SLOT_COUNT; ++i) {
        if (file_slots[i].atomic_target) finish_atomic(&file_slots[i], 0);
    }
}
#endif

int32_t __aevix_file_atomic_open(const uint8_t* path, int32_t len) {
#if defined(_WIN32)
    (void)path;
    (void)len;
    return 0;
#else
    if (!path || len <= 0 || memchr(path, 0, (size_t)len)) return 0;
    size_t index = 0;
    while (index < FILE_SLOT_COUNT && file_slots[index].file) ++index;
    if (index == FILE_SLOT_COUNT || next_file_handle > INT32_MAX) return 0;

    size_t parent_len = (size_t)len;
    while (parent_len && path[parent_len - 1] != '/') --parent_len;
    if (parent_len == (size_t)len) return 0;
    char* name = malloc((size_t)len + 1);
    if (!name) return 0;
    memcpy(name, path, (size_t)len);
    name[len] = '\0';

    char* target = strdup(name + parent_len);
    if (!target || !strcmp(target, ".") || !strcmp(target, "..")) {
        free(target);
        free(name);
        return 0;
    }
    name[parent_len] = '\0';
    int parent = open(parent_len ? name : ".", O_RDONLY | O_DIRECTORY | O_CLOEXEC);
    free(name);
    if (parent < 0) {
        free(target);
        return 0;
    }

    /* Anchor output to the opened directory, not to the current working
     * directory or a symlink re-resolved at commit. O_EXCL prevents reuse
     * of an existing entry; a different prefix prevents creating target. */
    const char* prefix = strncmp(target, ".aevix-output.", 14) == 0
        ? ".aevix-stage." : ".aevix-output.";
    static unsigned long long sequence;
    struct aevix_file_stream slot = {0};
    int fd = -1;
    for (int attempt = 0; attempt < 64; ++attempt) {
        int n = snprintf(slot.atomic_stage, sizeof(slot.atomic_stage), "%s%ld.%llu",
                         prefix, (long)getpid(), ++sequence);
        if (n < 0 || (size_t)n >= sizeof(slot.atomic_stage)) break;
        fd = openat(parent, slot.atomic_stage,
                    O_WRONLY | O_CREAT | O_EXCL | O_CLOEXEC, 0600);
        if (fd >= 0 || errno != EEXIST) break;
    }
    if (fd < 0) {
        close(parent);
        free(target);
        return 0;
    }

    FILE* file = fdopen(fd, "wb");
    static int exit_hook;
    if (!file || (!exit_hook && atexit(discard_atomic_streams) != 0)) {
        if (file) fclose(file);
        else close(fd);
        unlinkat(parent, slot.atomic_stage, 0);
        close(parent);
        free(target);
        return 0;
    }
    exit_hook = 1;
    slot.file = file;
    slot.handle = (int32_t)next_file_handle++;
    slot.status = FILE_OK;
    slot.mode = FILE_WRITE;
    slot.atomic_target = target;
    slot.atomic_parent = parent;
    file_slots[index] = slot;
    return slot.handle;
#endif
}

int32_t __aevix_file_atomic_commit(int32_t handle) {
#if defined(_WIN32)
    (void)handle;
    return 0;
#else
    struct aevix_file_stream* slot = stream_by_handle(handle);
    if (!slot || !slot->atomic_target) return 0;
    return finish_atomic(slot, 1);
#endif
}

int32_t __aevix_file_close(int32_t handle) {
    struct aevix_file_stream* slot = stream_by_handle(handle);
    if (!slot) return 0;
#if !defined(_WIN32)
    if (slot->atomic_target) return finish_atomic(slot, 0);
#endif
    FILE* f = slot->file;
    *slot = (struct aevix_file_stream){0};
    return f == stdin || fclose(f) == 0;
}

int32_t __aevix_file_status(int32_t handle) {
    struct aevix_file_stream* slot = stream_by_handle(handle);
    return slot ? slot->status : FILE_ERROR;
}

static int write_bytes(FILE* sink, const uint8_t* data, int32_t len) {
    if (len < 0 || (len > 0 && !data)) return 0;
    return len == 0 || fwrite(data, 1, (size_t)len, sink) == (size_t)len;
}

int32_t __aevix_file_put(int32_t handle, const uint8_t* data, int32_t len) {
    struct aevix_file_stream* slot = stream_by_handle(handle);
    if (!slot) return 0;
    if (slot->mode != FILE_WRITE || slot->status != FILE_OK ||
        !write_bytes(slot->file, data, len)) {
        slot->status = FILE_ERROR;
        return 0;
    }
    return 1;
}

/* Read-only output-terminal queries. Neither function consumes stdin or
 * changes console mode; callers re-query after a resize. */
int32_t __aevix_terminal_stdout_is_tty(void) {
#if defined(_WIN32)
    return 0; /* The ANSI terminal contract is POSIX for now. */
#else
    return isatty(STDOUT_FILENO) == 1;
#endif
}

int64_t __aevix_terminal_stdout_size(void) {
#if defined(_WIN32)
    return 0;
#else
    struct winsize size = {0};
    if (!__aevix_terminal_stdout_is_tty() ||
        ioctl(STDOUT_FILENO, TIOCGWINSZ, &size) != 0 ||
        size.ws_col == 0 || size.ws_row == 0) return 0;
    return (int64_t)size.ws_row * INT64_C(65536) + size.ws_col;
#endif
}

int32_t __aevix_stdout_put(const uint8_t* data, int32_t len) {
    return write_bytes(stdout, data, len) && fflush(stdout) == 0;
}

int32_t __aevix_file_replace(const uint8_t* path, int32_t plen,
                             const uint8_t* data, int32_t len) {
#if defined(_WIN32)
    (void)path; (void)plen; (void)data; (void)len;
    return 0;
#else
    if (!path || plen <= 0 || memchr(path, 0, (size_t)plen)) return 0;
    static const char suffix[] = ".aevix-output.XXXXXX";
    size_t parent = (size_t)plen;
    while (parent && path[parent - 1] != '/') --parent;
    if (parent == (size_t)plen) return 0;
    char* target = malloc((size_t)plen + 1);
    char* staging = malloc(parent + sizeof(suffix));
    if (!target || !staging) {
        free(target);
        free(staging);
        return 0;
    }
    memcpy(target, path, (size_t)plen);
    target[plen] = '\0';
    if (parent) memcpy(staging, path, parent);
    memcpy(staging + parent, suffix, sizeof(suffix));

    int changed = 0;
    int fd = mkstemp(staging);
    if (fd >= 0) {
        FILE* file = fdopen(fd, "wb");
        if (file) {
            int wrote = write_bytes(file, data, len);
            int closed = fclose(file) == 0;
            if (wrote && closed) changed = rename(staging, target) == 0;
        } else {
            close(fd);
        }
        if (!changed) unlink(staging);
    }
    free(staging);
    free(target);
    return changed;
#endif
}

int32_t __aevix_stderr_line(const uint8_t* data, int32_t len) {
    return write_bytes(stderr, data, len) && fputc('\n', stderr) != EOF
        && fflush(stderr) == 0;
}

/* Return at most limit data bytes, excluding LF and CRLF terminators.
 * Once the limit is exceeded, stop immediately and leave a terminal
 * status; do not drain an unbounded line. Private buffering grows on
 * demand and each successful result is copied into the current epoch. */
void __aevix_file_next(int32_t handle, int32_t limit, uint8_t** out_ptr, int32_t* out_len) {
    *out_ptr = NULL;
    *out_len = 0;
    struct aevix_file_stream* slot = stream_by_handle(handle);
    if (!slot || slot->status != FILE_OK) return;
    if (slot->mode != FILE_READ || limit <= 0) {
        slot->status = FILE_ERROR;
        return;
    }
    FILE* f = slot->file;
    uint8_t* bytes = NULL;
    size_t len = 0, cap = 0;
    int ch = fgetc(f);
    if (ch == EOF) {
        slot->status = ferror(f) ? FILE_ERROR : FILE_EOF;
        return;
    }
    while (ch != EOF && ch != '\n') {
        int next = (ch == '\r') ? fgetc(f) : EOF;
        if (ch == '\r' && next == '\n') {
            ch = '\n';
            break;
        }
        if (len == (size_t)limit) {
            slot->status = FILE_LIMIT;
            break;
        }
        if (len == cap) {
            size_t grown = cap ? cap + cap / 2 + 1 : 64;
            if (grown > (size_t)limit) grown = (size_t)limit;
            uint8_t* larger = realloc(bytes, grown);
            if (!larger) {
                slot->status = FILE_ERROR;
                break;
            }
            bytes = larger;
            cap = grown;
        }
        bytes[len++] = (uint8_t)ch;
        ch = (ch == '\r') ? next : fgetc(f);
    }
    if (ferror(f)) slot->status = FILE_ERROR;
    if (slot->status == FILE_OK && len > 0) {
        *out_ptr = __aevix_alloc((int32_t)len);
        memcpy(*out_ptr, bytes, len);
        *out_len = (int32_t)len;
    }
    free(bytes);
}

/* Read the remainder as exact bytes. Do not retain a partial result on
 * limit/IO error; a successful empty input is distinct via FILE_OK. */
void __aevix_file_contents(int32_t handle, int32_t limit, uint8_t** out_ptr, int32_t* out_len) {
    *out_ptr = NULL;
    *out_len = 0;
    struct aevix_file_stream* slot = stream_by_handle(handle);
    if (!slot || slot->status != FILE_OK) return;
    if (slot->mode != FILE_READ || limit < 0) {
        slot->status = FILE_ERROR;
        return;
    }
    FILE* f = slot->file;
    uint8_t* bytes = NULL;
    size_t len = 0, cap = 0;
    const size_t max = (size_t)limit;
    while (len < max) {
        if (len == cap) {
            size_t grown = cap ? cap + cap / 2 + 1 : 4096;
            if (grown > max) grown = max;
            uint8_t* larger = realloc(bytes, grown);
            if (!larger) {
                slot->status = FILE_ERROR;
                break;
            }
            bytes = larger;
            cap = grown;
        }
        size_t got = fread(bytes + len, 1, cap - len, f);
        len += got;
        if (ferror(f) || feof(f)) break;
        if (!got) {
            slot->status = FILE_ERROR;
            break;
        }
    }
    if (slot->status == FILE_OK && len == max && fgetc(f) != EOF)
        slot->status = FILE_LIMIT;
    if (ferror(f)) slot->status = FILE_ERROR;
    if (slot->status == FILE_OK && len) {
        *out_ptr = __aevix_alloc((int32_t)len);
        memcpy(*out_ptr, bytes, len);
        *out_len = (int32_t)len;
    }
    free(bytes);
}

/* Return a positive terminal-sized chunk before publishing EOF, even if
 * fread already reached it. Never return partial data after an I/O error. */
void __aevix_file_chunk(int32_t handle, int32_t limit, uint8_t** out_ptr, int32_t* out_len) {
    *out_ptr = NULL;
    *out_len = 0;
    struct aevix_file_stream* slot = stream_by_handle(handle);
    if (!slot || slot->status != FILE_OK) return;
    if (slot->mode != FILE_READ || limit <= 0) {
        slot->status = FILE_ERROR;
        return;
    }
    if (limit > 65536) {
        slot->status = FILE_LIMIT;
        return;
    }
    uint8_t bytes[65536];
    errno = 0;
    size_t got = fread(bytes, 1, (size_t)limit, slot->file);
    if (ferror(slot->file)) {
        slot->status = file_error_code(errno);
        return;
    }
    if (!got) {
        slot->status = feof(slot->file) ? FILE_EOF : FILE_ERROR;
        return;
    }
    *out_ptr = __aevix_alloc((int32_t)got);
    memcpy(*out_ptr, bytes, got);
    *out_len = (int32_t)got;
}

#if !defined(_WIN32)
enum { DIRECTORY_SLOT_COUNT = 32 };
struct aevix_directory {
    DIR* dir;
    int32_t handle;
    int32_t remaining;
    int status;
};
static struct aevix_directory directory_slots[DIRECTORY_SLOT_COUNT];

static struct aevix_directory* directory_by_handle(int32_t handle) {
    if (handle <= 0) return NULL;
    for (size_t i = 0; i < DIRECTORY_SLOT_COUNT; ++i) {
        if (directory_slots[i].handle == handle) return &directory_slots[i];
    }
    return NULL;
}
#endif

int32_t __aevix_dir_open(const uint8_t* path, int32_t len, int32_t max_entries) {
#if defined(_WIN32)
    (void)path;
    (void)len;
    (void)max_entries;
    return -FILE_ERROR;
#else
    if (max_entries < 0 || max_entries > 65536) return -FILE_LIMIT;
    size_t index = 0;
    while (index < DIRECTORY_SLOT_COUNT && directory_slots[index].dir) ++index;
    if (index == DIRECTORY_SLOT_COUNT || next_file_handle > INT32_MAX) return -FILE_LIMIT;
    char* name = stream_name(path, len);
    if (!name) return -FILE_ERROR;
    DIR* dir = opendir(name);
    int error = errno;
    free(name);
    if (!dir) return -file_error_code(error);
    int32_t handle = (int32_t)next_file_handle++;
    directory_slots[index] = (struct aevix_directory){dir, handle, max_entries, FILE_OK};
    return handle;
#endif
}

int32_t __aevix_dir_close(int32_t handle) {
#if defined(_WIN32)
    (void)handle;
    return 0;
#else
    struct aevix_directory* slot = directory_by_handle(handle);
    if (!slot) return 0;
    int ok = closedir(slot->dir) == 0;
    *slot = (struct aevix_directory){0};
    return ok;
#endif
}

int32_t __aevix_dir_status(int32_t handle) {
#if defined(_WIN32)
    (void)handle;
    return FILE_ERROR;
#else
    struct aevix_directory* slot = directory_by_handle(handle);
    return slot ? slot->status : FILE_ERROR;
#endif
}

void __aevix_dir_next(int32_t handle, uint8_t** out_ptr, int32_t* out_len) {
    *out_ptr = NULL;
    *out_len = 0;
#if defined(_WIN32)
    (void)handle;
#else
    struct aevix_directory* slot = directory_by_handle(handle);
    if (!slot || slot->status != FILE_OK) return;
    for (;;) {
        errno = 0;
        struct dirent* entry = readdir(slot->dir);
        if (!entry) {
            slot->status = errno ? file_error_code(errno) : FILE_EOF;
            return;
        }
        const char* name = entry->d_name;
        if (!strcmp(name, ".") || !strcmp(name, "..")) continue;
        if (slot->remaining == 0) {
            slot->status = FILE_LIMIT;
            return;
        }
        size_t length = strlen(name);
        *out_ptr = __aevix_alloc((int32_t)length);
        memcpy(*out_ptr, name, length);
        *out_len = (int32_t)length;
        --slot->remaining;
        return;
    }
#endif
}

/* to_int(s): parses the leading decimal integer of a slice. Leading whitespace
 * and an optional '-' are honored; parsing stops at the first non-digit.
 * Return zero when no prefix is present or its value does not fit int32_t. */
int32_t __aevix_parse_int(const uint8_t* s, int32_t len) {
    int32_t i = 0;
    while (i < len && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r')) ++i;
    int neg = 0;
    if (i < len && s[i] == '-') { neg = 1; ++i; }
    const uint32_t minimum_magnitude = (uint32_t)INT32_MAX + 1u;
    const uint32_t limit = neg ? minimum_magnitude : (uint32_t)INT32_MAX;
    uint32_t acc = 0;
    while (i < len && s[i] >= '0' && s[i] <= '9') {
        uint32_t digit = (uint32_t)(s[i] - '0');
        if (acc > (limit - digit) / 10u) return 0;
        acc = acc * 10u + digit;
        ++i;
    }
    if (neg && acc == minimum_magnitude) return INT32_MIN;
    return neg ? -(int32_t)acc : (int32_t)acc;
}

/* to_float(s): parses the leading floating-point number of a slice using a
 * NUL-terminated arena copy so strtod never reads past the slice. */
double __aevix_parse_double(const uint8_t* s, int32_t len) {
    uint8_t* buf = (uint8_t*)__aevix_alloc(len + 1);
    memcpy(buf, s, (size_t)len);
    buf[len] = '\0';
    return strtod((const char*)buf, NULL);
}

/* to_str(int): renders an integer with "%d" into arena memory. */
void __aevix_int_to_str(int32_t n, uint8_t** out_ptr, int32_t* out_len) {
    uint8_t* buf = (uint8_t*)__aevix_alloc(32);
    int m = snprintf((char*)buf, 32, "%d", (int)n);
    *out_ptr = buf;
    *out_len = m < 0 ? 0 : (int32_t)m;
}

/* to_str(float): renders a double with "%f" (6 decimals), matching print. The
 * buffer is sized for the longest %f form (huge exponents pad out to ~300
 * chars); m is clamped so a truncated render never reports a bogus length. */
void __aevix_double_to_str(double d, uint8_t** out_ptr, int32_t* out_len) {
    enum { CAP = 400 };
    uint8_t* buf = (uint8_t*)__aevix_alloc(CAP);
    int m = snprintf((char*)buf, CAP, "%f", d);
    *out_ptr = buf;
    *out_len = m < 0 ? 0 : (m >= CAP ? CAP - 1 : (int32_t)m);
}

/* to_str(i64) / to_str(u64): renders a 64-bit integer in signed or unsigned
 * form. The buffer is sized at 32 bytes (20 digits + sign + nul). */
void __aevix_i64_to_str(int64_t n, uint8_t** out_ptr, int32_t* out_len) {
    uint8_t* buf = (uint8_t*)__aevix_alloc(32);
    int m = snprintf((char*)buf, 32, "%lld", (long long)n);
    *out_ptr = buf;
    *out_len = m < 0 ? 0 : (int32_t)m;
}

void __aevix_u64_to_str(uint64_t n, uint8_t** out_ptr, int32_t* out_len) {
    uint8_t* buf = (uint8_t*)__aevix_alloc(32);
    int m = snprintf((char*)buf, 32, "%llu", (unsigned long long)n);
    *out_ptr = buf;
    *out_len = m < 0 ? 0 : (int32_t)m;
}

/* substr(s, start, count): clamps the range to the slice and copies the chosen
 * segment into the arena. Out-of-range start yields an empty string. */
void __aevix_substr(const uint8_t* s, int32_t len, int32_t start, int32_t count,
                    uint8_t** out_ptr, int32_t* out_len) {
    if (start < 0) start = 0;
    if (start > len) start = len;
    if (count < 0) count = 0;
    int32_t avail = len - start;
    if (count > avail) count = avail;
    uint8_t* buf = count > 0 ? (uint8_t*)__aevix_alloc(count) : NULL;
    if (count > 0) memcpy(buf, s + start, (size_t)count);
    *out_ptr = buf;
    *out_len = count;
}

/* split(s, sep): returns a string[] slice — an arena-allocated array of
 * { ptr, len } sub-slices, one per piece of s split on every sep occurrence.
 * An empty separator is treated as "no split" and yields a single-element
 * array containing s itself. Empty pieces are preserved, so "a,,b" split by
 * "," gives ["a", "", "b"] and "a,b," gives ["a", "b", ""]. */
void __aevix_split(const uint8_t* s, int32_t slen, const uint8_t* sep, int32_t seplen,
                   uint8_t** out_ptr, int32_t* out_len) {
    typedef struct { uint8_t* ptr; int32_t len; } aevix_str;
    if (seplen <= 0) {
        aevix_str* arr = (aevix_str*)__aevix_alloc((int32_t)sizeof(aevix_str));
        uint8_t* copy = slen > 0 ? (uint8_t*)__aevix_alloc(slen) : NULL;
        if (slen > 0) memcpy(copy, s, (size_t)slen);
        arr[0].ptr = copy;
        arr[0].len = slen;
        *out_ptr = (uint8_t*)arr;
        *out_len = 1;
        return;
    }
    int32_t count = 1;
    for (int32_t i = 0; i + seplen <= slen; ++i) {
        int32_t j = 0;
        while (j < seplen && s[i + j] == sep[j]) ++j;
        if (j == seplen) {
            ++count;
            i += seplen - 1;
        }
    }
    aevix_str* arr = (aevix_str*)__aevix_alloc((int32_t)(sizeof(aevix_str) * count));
    int32_t idx = 0;
    int32_t start = 0;
    for (int32_t i = 0; i + seplen <= slen; ++i) {
        int32_t j = 0;
        while (j < seplen && s[i + j] == sep[j]) ++j;
        if (j == seplen) {
            int32_t span = i - start;
            uint8_t* copy = span > 0 ? (uint8_t*)__aevix_alloc(span) : NULL;
            if (span > 0) memcpy(copy, s + start, (size_t)span);
            arr[idx].ptr = copy;
            arr[idx].len = span;
            ++idx;
            i += seplen - 1;
            start = i + 1;
        }
    }
    int32_t tail = slen - start;
    uint8_t* tcopy = tail > 0 ? (uint8_t*)__aevix_alloc(tail) : NULL;
    if (tail > 0) memcpy(tcopy, s + start, (size_t)tail);
    arr[idx].ptr = tcopy;
    arr[idx].len = tail;
    *out_ptr = (uint8_t*)arr;
    *out_len = count;
}

/* ------------------------------------------------------------------ */
/* rand(max) -> int: random int in [0, max)                          */
/* ------------------------------------------------------------------ */
int32_t aevix_rand(int32_t max) {
    if (max <= 0) return 0;
    return (int32_t)(rand() % (unsigned)max);
}

/* ------------------------------------------------------------------ */
/* String builtins                                                    */
/* ------------------------------------------------------------------ */

/* trim(s): strip leading/trailing whitespace */
void __aevix_trim(const uint8_t* s, int32_t slen, uint8_t** out_ptr, int32_t* out_len) {
    int32_t start = 0;
    while (start < slen && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r')) ++start;
    int32_t end = slen - 1;
    while (end >= start && (s[end] == ' ' || s[end] == '\t' || s[end] == '\n' || s[end] == '\r')) --end;
    int32_t len = end - start + 1;
    if (len <= 0) { *out_ptr = NULL; *out_len = 0; return; }
    uint8_t* buf = (uint8_t*)__aevix_alloc(len);
    memcpy(buf, s + start, (size_t)len);
    *out_ptr = buf;
    *out_len = len;
}

/* contains(haystack, needle): returns 1 if needle is found */
int32_t __aevix_contains(const uint8_t* hay, int32_t hlen, const uint8_t* ndl, int32_t nlen) {
    if (nlen == 0) return 1;
    if (nlen > hlen) return 0;
    for (int32_t i = 0; i <= hlen - nlen; ++i) {
        if (memcmp(hay + i, ndl, (size_t)nlen) == 0) return 1;
    }
    return 0;
}

/* replace(s, old, new): replace all occurrences of old with new */
void __aevix_replace(const uint8_t* s, int32_t slen,
                     const uint8_t* old, int32_t oldlen,
                     const uint8_t* nw, int32_t newlen,
                     uint8_t** out_ptr, int32_t* out_len) {
    if (oldlen == 0 || slen == 0) {
        uint8_t* buf = (uint8_t*)__aevix_alloc(slen);
        if (slen > 0) memcpy(buf, s, (size_t)slen);
        *out_ptr = buf;
        *out_len = slen;
        return;
    }
    /* count occurrences */
    int32_t count = 0;
    int32_t i = 0;
    while (i <= slen - oldlen) {
        if (memcmp(s + i, old, (size_t)oldlen) == 0) {
            ++count;
            i += oldlen;
        } else {
            ++i;
        }
    }
    if (count == 0) {
        uint8_t* buf = (uint8_t*)__aevix_alloc(slen);
        memcpy(buf, s, (size_t)slen);
        *out_ptr = buf;
        *out_len = slen;
        return;
    }
    int32_t result_len = slen + count * (newlen - oldlen);
    uint8_t* buf = (uint8_t*)__aevix_alloc(result_len);
    int32_t out = 0;
    i = 0;
    while (i < slen) {
        if (i <= slen - oldlen && memcmp(s + i, old, (size_t)oldlen) == 0) {
            if (newlen > 0) memcpy(buf + out, nw, (size_t)newlen);
            out += newlen;
            i += oldlen;
        } else {
            buf[out] = s[i];
            ++out;
            ++i;
        }
    }
    *out_ptr = buf;
    *out_len = result_len;
}

/* upper(s): convert to uppercase */
void __aevix_upper(const uint8_t* s, int32_t slen, uint8_t** out_ptr, int32_t* out_len) {
    uint8_t* buf = (uint8_t*)__aevix_alloc(slen);
    for (int32_t i = 0; i < slen; ++i) {
        buf[i] = (s[i] >= 'a' && s[i] <= 'z') ? s[i] - 32 : s[i];
    }
    *out_ptr = buf;
    *out_len = slen;
}

/* lower(s): convert to lowercase */
void __aevix_lower(const uint8_t* s, int32_t slen, uint8_t** out_ptr, int32_t* out_len) {
    uint8_t* buf = (uint8_t*)__aevix_alloc(slen);
    for (int32_t i = 0; i < slen; ++i) {
        buf[i] = (s[i] >= 'A' && s[i] <= 'Z') ? s[i] + 32 : s[i];
    }
    *out_ptr = buf;
    *out_len = slen;
}

/* startswith(s, prefix): returns 1 if s starts with prefix */
int32_t __aevix_startswith(const uint8_t* s, int32_t slen, const uint8_t* pre, int32_t plen) {
    if (plen > slen) return 0;
    return memcmp(s, pre, (size_t)plen) == 0;
}

/* endswith(s, suffix): returns 1 if s ends with suffix */
int32_t __aevix_endswith(const uint8_t* s, int32_t slen, const uint8_t* suf, int32_t slen2) {
    if (slen2 > slen) return 0;
    return memcmp(s + slen - slen2, suf, (size_t)slen2) == 0;
}

/* char_at(s, index, out_ptr, out_len): extract single character as string */
void __aevix_char_at(const uint8_t* s, int32_t slen, int32_t idx, uint8_t** out_ptr, int32_t* out_len) {
    if (idx < 0 || idx >= slen) { *out_ptr = NULL; *out_len = 0; return; }
    uint8_t* buf = (uint8_t*)__aevix_alloc(1);
    buf[0] = s[idx];
    *out_ptr = buf;
    *out_len = 1;
}

/* Return an unsigned byte without allocating a temporary string. */
void __aevix_string_from_bytes(const uint8_t* bytes, int32_t length, int32_t count,
                               uint8_t** out, int32_t* out_length) {
    *out = NULL;
    *out_length = 0;
    if (!bytes || count <= 0 || count > length) return;
    uint8_t* dest = __aevix_alloc(count);
    memcpy(dest, bytes, (size_t)count);
    *out = dest;
    *out_length = count;
}

int32_t __aevix_byte_at(const uint8_t* s, int32_t len, int32_t index) {
    return index < 0 || index >= len ? -1 : (int32_t)s[index];
}

/* str_hash(s, len): stable FNV-1a hash, masked to a non-negative i32 */
int32_t __aevix_str_hash(const uint8_t* s, int32_t slen) {
    uint32_t h = 2166136261u;
    for (int32_t i = 0; i < slen; ++i) {
        h ^= (uint32_t)s[i];
        h *= 16777619u;
    }
    return (int32_t)(h & 0x7fffffffu);
}

/* join(sep, arr, count, out_ptr, out_len): join string array with separator */
/* arr is a pointer to aevix_str structs { uint8_t* ptr; int32_t len; } */
typedef struct { uint8_t* ptr; int32_t len; } aevix_str_ref;
void __aevix_join(const uint8_t* sep, int32_t seplen,
                  const aevix_str_ref* arr, int32_t count,
                  uint8_t** out_ptr, int32_t* out_len) {
    if (count == 0) { *out_ptr = NULL; *out_len = 0; return; }
    int32_t total = 0;
    for (int32_t i = 0; i < count; ++i) total += arr[i].len;
    if (count > 1) total += seplen * (count - 1);
    uint8_t* buf = (uint8_t*)__aevix_alloc(total);
    int32_t pos = 0;
    for (int32_t i = 0; i < count; ++i) {
        if (arr[i].len > 0) memcpy(buf + pos, arr[i].ptr, (size_t)arr[i].len);
        pos += arr[i].len;
        if (i < count - 1 && seplen > 0) {
            memcpy(buf + pos, sep, (size_t)seplen);
            pos += seplen;
        }
    }
    *out_ptr = buf;
    *out_len = total;
}

#include "aevix_task_pair.inc"
#include "aevix_scalar_pool.inc"
#include "aevix_fifo_input.inc"

/* assert(cond): if cond is 0, print error and exit(1) */
void aevix_assert(int32_t cond) {
    if (!cond) {
        fprintf(stderr, "Assertion failed\n");
        exit(1);
    }
}

/* ------------------------------------------------------------------ */
/* Float math intrinsics                                              */
/* ------------------------------------------------------------------ */

double __aevix_sqrt_f64(double x) { return sqrt(x); }
double __aevix_sin_f64(double x) { return sin(x); }
double __aevix_cos_f64(double x) { return cos(x); }
double __aevix_tan_f64(double x) { return tan(x); }
double __aevix_log_f64(double x) { return log(x); }
double __aevix_exp_f64(double x) { return exp(x); }
double __aevix_floor_f64(double x) { return floor(x); }
double __aevix_ceil_f64(double x) { return ceil(x); }
double __aevix_pow_f64(double base, double exp) { return pow(base, exp); }

/* Time is independent of the arena and the local calendar. POSIX clock
 * samples are converted without overflowing the signed language type. */
int64_t __aevix_time_monotonic_ns(void) {
#if defined(_WIN32)
    return -1;
#else
    struct timespec value = {0};
    if (clock_gettime(CLOCK_MONOTONIC, &value) != 0 ||
        value.tv_sec < 0 || value.tv_nsec < 0 || value.tv_nsec >= 1000000000L)
        return -1;
    const uint64_t seconds = (uint64_t)value.tv_sec;
    const uint64_t nanos = (uint64_t)value.tv_nsec;
    if (seconds > ((uint64_t)INT64_MAX - nanos) / UINT64_C(1000000000))
        return -1;
    return (int64_t)(seconds * UINT64_C(1000000000) + nanos);
#endif
}

/* 0: completed; -1: out of range; -2: interrupted; -3: OS unavailable.
 * Do not silently retry after interruption: control belongs to the caller. */
int32_t __aevix_time_sleep_ns(int64_t nanos) {
    if (nanos < 0 || nanos > INT64_C(86400000000000)) return -1;
    if (nanos == 0) return 0;
#if defined(_WIN32)
    return -3;
#else
    const struct timespec request = {
        (time_t)(nanos / INT64_C(1000000000)),
        (long)(nanos % INT64_C(1000000000))
    };
    if (nanosleep(&request, NULL) == 0) return 0;
    return errno == EINTR ? -2 : -3;
#endif
}
