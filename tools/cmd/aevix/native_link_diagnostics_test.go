package main

import (
	"strings"
	"testing"
)

func TestNativeLinkHint(t *testing.T) {
	cases := []struct{ stderr, want string }{
		{"Undefined symbols for architecture arm64:", "unresolved native symbol"},
		{"/usr/bin/ld: undefined reference to score", "unresolved native symbol"},
		{"ld.lld: error: undefined symbol: score", "unresolved native symbol"},
		{"ld: library not found for -lfoo", "could not find a library"},
		{"/usr/bin/ld: cannot find -lfoo: No such file", "could not find a library"},
		{"ld: wrong object architecture", ""},
	}
	for _, c := range cases {
		got := nativeLinkHint(c.stderr)
		if (c.want == "" && got != "") || !strings.Contains(got, c.want) {
			t.Errorf("nativeLinkHint(%q) = %q; want %q", c.stderr, got, c.want)
		}
	}
}

func TestLinkDiagnosticPrefixIsBounded(t *testing.T) {
	var p linkDiagnosticPrefix
	data := make([]byte, linkDiagnosticLimit+9)
	n, err := p.Write(data)
	if n != len(data) || err != nil || len(p.data) != linkDiagnosticLimit {
		t.Fatalf("prefix length %d, wrote %d bytes, error %v", len(p.data), n, err)
	}
}
