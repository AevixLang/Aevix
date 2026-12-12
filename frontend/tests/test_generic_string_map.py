"""Check typed string maps through parsing, semantic analysis and native execution."""

from test_tagged_enum import run_native_examples


def test_standard_string_map_handles_probe_chains_growth_records_and_epochs():
    run_native_examples({"generic-string-map": (r"""
import "std:collections" as collections;
struct Player { score: i64, nick: string }

let scores = collections.new_string_map<int>();
assert(str_hash("A") % 16 == str_hash("Q") % 16);
assert(collections.string_map_set<int>(ref scores, "A", 0));
assert(collections.string_map_set<int>(ref scores, "Q", 12));
assert(collections.string_map_set<int>(ref scores, "", 3));
assert(collections.string_map_set<int>(ref scores, "я🙂", 4));
print match(collections.string_map_get<int>(scores, "A")) { case Option.Some(value) => value, case Option.None => -1 };
print match(collections.string_map_remove<int>(ref scores, "A")) { case Option.Some(value) => value, case Option.None => -1 };
print match(collections.string_map_get<int>(scores, "A")) { case Option.Some(value) => value, case Option.None => -1 };
print match(collections.string_map_get<int>(scores, "Q")) { case Option.Some(value) => value, case Option.None => -1 };
assert(collections.string_map_set<int>(ref scores, "a", 9));
assert(collections.string_map_set<int>(ref scores, "Q", 17));
print collections.string_map_len<int>(scores);
let i = 0;
while (i < 140) {
    assert(collections.string_map_set<int>(ref scores, to_str(i), i));
    i += 1;
}
print collections.string_map_len<int>(scores);
print match(collections.string_map_get<int>(scores, "Q")) { case Option.Some(value) => value, case Option.None => -1 };
print match(collections.string_map_get<int>(scores, "")) { case Option.Some(value) => value, case Option.None => -1 };
print match(collections.string_map_get<int>(scores, "я🙂")) { case Option.Some(value) => value, case Option.None => -1 };
print match(collections.string_map_get<int>(scores, "139")) { case Option.Some(value) => value, case Option.None => -1 };
let players = collections.new_string_map<Player>();
let points: i64 = 10;
assert(collections.string_map_set<Player>(ref players, "p1", Player { points, "лиса" }));
epoch {
    print collections.string_map_set<int>(ref scores, "Q", 500);
    print collections.string_map_clear<Player>(ref players);
}
match(collections.string_map_remove<Player>(ref players, "p1")) {
    case Option.Some(p): { print p.nick, p.score; }
    case Option.None: { print "missing"; }
}
print collections.string_map_len<Player>(players);
assert(collections.string_map_clear<int>(ref scores));
print collections.string_map_len<int>(scores);
print match(collections.string_map_get<int>(scores, "139")) { case Option.Some(value) => value, case Option.None => -1 };
""", "0\n0\n-1\n12\n4\n144\n17\n3\n4\n139\nfalse\nfalse\nлиса 10\n0\n0\n-1\n")})


def test_string_map_matches_reference_through_deterministic_insert_delete_churn():
    run_native_examples({"generic-string-map-oracle": ("""
import "std:collections" as collections;
let values = collections.new_string_map<int>();
let present = new int[67];
let expected = new int[67];
let seed = 53;
let step = 0;
let count = 0;
while (step < 1400) {
    seed = (seed * 109 + 89) % 991;
    let index = seed % 67;
    let key = to_str(index);
    let action = seed % 3;
    if (action == 0) {
        let v = expected[index];
        let had = present[index];
        match(collections.string_map_remove<int>(ref values, key)) {
            case Option.Some(old): { assert(had == 1 && old == v); }
            case Option.None: { assert(had == 0); }
        }
        count -= had;
        present[index] = 0;
    } else {
        count += 1 - present[index];
        present[index] = 1;
        expected[index] = step;
        assert(collections.string_map_set<int>(ref values, key, step));
    }
    assert(collections.string_map_len<int>(values) == count);
    let probe = 0;
    while (probe < 67) {
        match(collections.string_map_get<int>(values, to_str(probe))) {
            case Option.Some(found): { assert(present[probe] == 1 && found == expected[probe]); }
            case Option.None: { assert(present[probe] == 0); }
        }
        probe += 1;
    }
    step += 1;
}
print "hash-map-oracle-ok";
""", "hash-map-oracle-ok\n")})
