"""The current arena identity is restored on exit and never reused."""

from test_file_streams import run_stream


def test_arena_identity_distinguishes_siblings_and_restores_parent(tmp_path):
    result = run_stream(tmp_path, '''
let root: i64 = arena_epoch_id();
assert(root == 0);
let previous: i64 = 0;
epoch {
    previous = arena_epoch_id();
    assert(previous != root);
    let first_child: i64 = 0;
    epoch {
        first_child = arena_epoch_id();
        assert(first_child != previous);
    }
    assert(arena_epoch_id() == previous);
    epoch {
        assert(arena_epoch_id() != first_child);
    }
    assert(arena_epoch_id() == previous);
}
assert(arena_epoch_id() == root);
epoch {
    assert(arena_epoch_id() != previous);
}
assert(arena_epoch_id() == root);
for i in 0..<4 {
    epoch {
        assert(arena_epoch_id() > previous);
        previous = arena_epoch_id();
        continue;
    }
}
assert(arena_epoch_id() == root);
print 42;
''')
    assert result.returncode == 0, (result.stdout, result.stderr)
    assert result.stdout.splitlines()[-1] == "42"


def test_arena_epoch_identity_checks_arity(tmp_path):
    result = run_stream(tmp_path, "print arena_epoch_id(1);", command="check")
    assert result.returncode != 0
    assert "arena_epoch_id() expects no arguments" in result.stderr
