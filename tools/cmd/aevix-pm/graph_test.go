package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestLockedGraphChecksMissingPinsVersionAndCycles(t *testing.T) {
	root := makeProject(t)
	one := makeDepDir(t, root, "alpha", "1.0.0")
	two := makeDepDir(t, root, "beta", "2.0.0")
	if err := cmdInit([]string{"app"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alpha", "beta"} {
		if err := cmdAdd([]string{name, "--path", name}); err != nil {
			t.Fatal(err)
		}
	}
	declare := func(dir, name, version, dep, path, requirement string) {
		t.Helper()
		putText(t, filepath.Join(dir, manifestName), fmt.Sprintf("[package]\nname=%q\nversion=%q\n[dependencies]\n%s={path=%q,version=%q}\n", name, version, dep, path, requirement))
	}
	check := func(want string) {
		t.Helper()
		err := cmdInstall([]string{"--locked"})
		if want == "" && err == nil {
			return
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v, want %q", err, want)
		}
	}
	declare(one, "alpha", "1.0.0", "beta", "../beta", "^2.0")
	check("")
	declare(one, "alpha", "1.0.0", "beta", "../beta", "^1.0")
	check("dependency source or version conflict: app -> alpha -> beta")
	declare(one, "alpha", "1.0.0", "gamma", "../beta", "^2.0")
	check("unresolved transitive dependency: app -> alpha -> gamma")
	declare(one, "alpha", "1.0.0", "beta", "../beta", "^2.0")
	declare(two, "beta", "2.0.0", "alpha", "../alpha", "^1.0")
	check("dependency cycle: app -> alpha -> beta -> alpha")
}
