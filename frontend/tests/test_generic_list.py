"""Exercise the standard generic list on scalars, text and nominal records."""

from test_tagged_enum import run_native_examples


def test_standard_list_grows_and_preserves_ownership():
    run_native_examples({"generic-list": ("""
import "std:collections" as collections;
struct Player { score: i64 }

let ints = collections.new_list<int>();
let strings = collections.new_list<string>();
let players = collections.new_list<Player>();
let pscore: i64 = 40;
let i = 0;
while (i < 9) {
    assert(collections.list_push<int>(ref ints, i));
    assert(collections.list_push<string>(ref strings, to_str(i)));
    assert(collections.list_push<Player>(ref players, Player { pscore }));
    i += 1;
}
assert(collections.list_set<int>(ref ints, 0, 100));
assert(!collections.list_set<int>(ref ints, 15, 2));
print collections.list_len<int>(ints), collections.list_len<string>(strings), collections.list_len<Player>(players);
epoch {
    print collections.list_push<int>(ref ints, 500);
    print collections.list_clear<string>(ref strings);
}
print match(collections.list_get<int>(ints, 0)) { case Option.Some(v) => v, case Option.None => 0 };
print match(collections.list_pop<string>(ref strings)) { case Option.Some(v) => v, case Option.None => "empty" };
match(collections.list_get<Player>(players, 8)) {
    case Option.Some(p): { print p.score; }
    case Option.None: { print "missing"; }
}
print collections.list_len<int>(ints), collections.list_len<string>(strings);
""", "9 9 9\nfalse\nfalse\n100\n8\n40\n9 8\n")})
