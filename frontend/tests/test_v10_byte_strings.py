"""Native tests for copying a byte-array prefix into a string."""

from test_arrays import run_and_capture


def test_bytes_to_string_copies_and_checks_length():
    ec, out, err = run_and_capture('''
        let a = new u8[3];
        a[0] = to_u8(65);
        a[1] = to_u8(0);
        a[2] = to_u8(66);
        let s = string_from_bytes(a, 2);
        a[0] = to_u8(88);
        print len(s), byte_at(s, 0), byte_at(s, 1);
        print len(string_from_bytes(a, 4)), len(string_from_bytes(a, -1));
    ''')
    assert ec == 0, err
    assert out == ["2 65 0", "0 0"]
