"""Interleave real allocator states without running Aevix jobs concurrently."""

from pathlib import Path
import subprocess


ROOT = Path(__file__).resolve().parents[2]


def test_allocator_checkpoints_are_bound_to_their_arena(tmp_path):
    fixture = tmp_path / "isolation.c"
    fixture.write_text(
        r"""
/* Include the source so private helpers need not become exported runtime ABI. */
#include "aevix_runtime.c"

#define REQUIRE(condition) do { if (!(condition)) { \
    fprintf(stderr, "line %d: %s\n", __LINE__, #condition); return 1; \
} } while (0)
#define BIG (64 * 1024 * 1024 + 128)

static size_t chunk_count(const arena_state* state) {
    size_t count = 0;
    for (arena_chunk* p = state->cur_chunk; p != NULL; p = p->previous)
        ++count;
    return count;
}

static void dispose_fixture(arena_state* state) {
    while (state->cur_chunk != NULL) {
        arena_chunk* p = state->cur_chunk;
        state->cur_chunk = p->previous;
        release_chunk(p);
    }
    free(state);
}

static int exercise_pair(void) {
    arena_state* a = calloc(1, sizeof(*a));
    arena_state* b = calloc(1, sizeof(*b));
    REQUIRE(a && b && arena_epoch_id(a) == 0 && arena_epoch_id(b) == 0);
    uint8_t* a_root = arena_alloc(a, 32);
    uint8_t* b_root = arena_alloc(b, 32);
    REQUIRE(a_root != b_root);
    REQUIRE((uintptr_t)a_root % 64u == 0 && (uintptr_t)b_root % 64u == 0);
    a_root[0] = 4;
    b_root[0] = 5;

    const arena_checkpoint a_outer = arena_epoch_begin(a);
    REQUIRE(arena_epoch_id(b) == 0);
    const arena_checkpoint b_outer = arena_epoch_begin(b);
    REQUIRE(a_outer.depth == b_outer.depth && arena_epoch_id(a) == arena_epoch_id(b));
    uint8_t* a_big = arena_alloc(a, BIG);
    uint8_t* b_big = arena_alloc(b, BIG);
    REQUIRE(chunk_count(a) == 2 && chunk_count(b) == 2);
    a_big[BIG - 1] = 6;
    b_big[BIG - 1] = 7;

    /* A foreign checkpoint at the same depth must not mutate either state. */
    REQUIRE(!arena_epoch_end(a, b_outer));
    REQUIRE(!arena_epoch_end(b, a_outer));
    REQUIRE(chunk_count(a) == 2 && chunk_count(b) == 2);
    REQUIRE(arena_epoch_id(a) == 1 && arena_epoch_id(b) == 1);

    const arena_checkpoint a_inner = arena_epoch_begin(a);
    REQUIRE(arena_epoch_id(a) == 2 && arena_epoch_id(b) == 1);
    uint8_t* a_inner_data = arena_alloc(a, BIG);
    a_inner_data[BIG - 1] = 8;
    REQUIRE(chunk_count(a) == 3 && chunk_count(b) == 2);
    REQUIRE(arena_epoch_end(a, a_inner));
    REQUIRE(chunk_count(a) == 2 && arena_epoch_id(a) == 1);
    REQUIRE(a_big[BIG - 1] == 6 && b_big[BIG - 1] == 7);
    REQUIRE(arena_epoch_end(a, a_outer));
    REQUIRE(chunk_count(a) == 1 && arena_epoch_id(a) == 0 && a_root[0] == 4);
    REQUIRE(arena_epoch_begin(a).depth == 1 && arena_epoch_id(a) == 3);
    dispose_fixture(a);
    REQUIRE(b_root[0] == 5 && b_big[BIG - 1] == 7 && arena_epoch_id(b) == 1);

    REQUIRE(arena_epoch_begin(b).depth == 2 && arena_epoch_id(b) == 2);
    uint8_t* b_inner_data = arena_alloc(b, BIG);
    b_inner_data[BIG - 1] = 9;
    REQUIRE(chunk_count(b) == 3 && arena_epoch_end(b, b_outer));
    REQUIRE(chunk_count(b) == 1 && arena_epoch_id(b) == 0 && b_root[0] == 5);
    dispose_fixture(b);
    return 0;
}

int main(void) {
    uint8_t* root = __aevix_alloc(32);
    root[0] = 42;
    REQUIRE(__aevix_arena_epoch_id() == 0);
    const int32_t saved = __aevix_epoch_begin();
    REQUIRE(saved == 1 && __aevix_arena_epoch_id() == 1);
    for (unsigned i = 0; i < 32; ++i) REQUIRE(exercise_pair() == 0);
    REQUIRE(__aevix_arena_epoch_id() == 1 && root[0] == 42);
    __aevix_epoch_end(saved);
    REQUIRE(__aevix_arena_epoch_id() == 0 && root[0] == 42);
    puts("32 arena pairs preserved roots and rejected foreign checkpoints");
    return 0;
}
""",
        encoding="utf-8",
    )
    program = tmp_path / "arena-isolation.exe"
    subprocess.run(
        [
            "clang", "-O2", "-Wall", "-Wextra", "-Werror",
            "-I", ROOT / "backend" / "src", fixture, "-lm", "-o", program,
        ],
        check=True,
        timeout=30,
    )
    run = subprocess.run([program], capture_output=True, check=True, timeout=20)
    assert run.stdout.splitlines() == [b"32 arena pairs preserved roots and rejected foreign checkpoints"]
    assert not run.stderr
