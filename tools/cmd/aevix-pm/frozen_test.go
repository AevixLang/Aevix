package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func putText(t *testing.T, filename, text string) {
	t.Helper()
	if err := os.WriteFile(filename, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func getBytes(t *testing.T, filename string) []byte {
	t.Helper()
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLockedInstallDoesNotWriteProjectInputs(t *testing.T) {
	root := makeProject(t)
	if err := cmdInit([]string{"app"}); err != nil {
		t.Fatal(err)
	}
	makeDepDir(t, root, "math", "1.0.0")
	if err := cmdAdd([]string{"math", "--path", "math"}); err != nil {
		t.Fatal(err)
	}
	manifest := string(getBytes(t, manifestName))
	lock := getBytes(t, lockName)
	if err := cmdInstall([]string{"--locked"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(getBytes(t, lockName), lock) || string(getBytes(t, manifestName)) != manifest {
		t.Fatal("locked installation modified a project input")
	}

	irrelevant := manifest + "\n[custom]\nflag = true # ignored by package manager\n"
	putText(t, manifestName, irrelevant)
	if err := cmdInstall([]string{"--locked"}); err != nil {
		t.Fatalf("unrelated settings invalidated the lock: %v", err)
	}

	for _, tc := range []struct{ old, next, want string }{
		{`version = "1.0.0"`, `version = "^1.0.0"`, "declarations changed"},
		{`path = "math"`, `path = "../different"`, "path changed"},
		{`path = "math"`, `ptah = "math"`, "unknown dependency key"},
		{`path = "math"`, `path = "math", path = "duplicate"`, "repeated key"},
	} {
		putText(t, manifestName, strings.Replace(manifest, tc.old, tc.next, 1))
		if err := cmdInstall([]string{"--locked"}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("changed %q: got %v, want %q", tc.next, err, tc.want)
		}
		if !bytes.Equal(getBytes(t, lockName), lock) {
			t.Fatal("failed preparation modified the lock")
		}
	}
}

func TestLockedInstallAcceptsCompatibleLegacyPathPin(t *testing.T) {
	root := makeProject(t)
	makeDepDir(t, root, "arithmetic", "1.0.0")
	putText(t, manifestName, "[package]\nname = \"app\"\nversion = \"0.1.0\"\n[dependencies]\narithmetic = { path = \"arithmetic\" }\n")
	l := &Lock{Name: "app", Version: "0.1.0", Dependencies: map[string]LockDep{
		"arithmetic": {Path: "arithmetic", Version: "1.0.0"},
	}}
	if err := writeLock(root, l); err != nil {
		t.Fatal(err)
	}
	if err := cmdInstall([]string{"--locked"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "lib")); !os.IsNotExist(err) {
		t.Fatalf("unexpected package manager output directory: %v", err)
	}
}

func TestLockedInstallRejectsDivergentJSONInterpretations(t *testing.T) {
	root := makeProject(t)
	makeDepDir(t, root, "calc", "1.0.0")
	putText(t, manifestName, "[package]\nname = \"app\"\nversion = \"0.1.0\"\n[dependencies]\ncalc = { path = \"calc\" }\n")
	for _, tc := range []struct{ object, want string }{
		{`"path":"calc","path":"elsewhere","version":"1.0.0"`, "duplicate"},
		{`"PATH":"calc","version":"1.0.0"`, "unknown pin key"},
		{`"path":null,"version":"1.0.0"`, "invalid lock value"},
	} {
		putText(t, lockName, `{"name":"app","version":"0.1.0","dependencies":{"calc":{`+tc.object+`}}}`)
		if err := cmdInstall([]string{"--locked"}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("bad lock %q: got %v, want %q", tc.object, err, tc.want)
		}
	}
}
