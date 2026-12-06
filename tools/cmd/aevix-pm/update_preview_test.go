package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUpdatePreviewCLI(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "aevix-pm")
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	root := makeProject(t)
	cache := t.TempDir()
	t.Setenv("AEVIX_CACHE_DIR", cache)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	if err := cmdInit([]string{"app"}); err != nil {
		t.Fatal(err)
	}
	remotes := t.TempDir()
	source := makeGitDep(t, remotes, "gitdep", "1.0.0")
	other := makeDepDir(t, root, "other", "1.0.0")
	for _, args := range [][]string{{"gitdep", "--git", source}, {"other", "--path", other}} {
		if err := cmdAdd(args); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := readLock(root)
	if err != nil {
		t.Fatal(err)
	}
	oldCommit := lock.Dependencies["gitdep"].Rev
	makeGitDep(t, remotes, "gitdep", "2.0.0")
	newCommit := gitRevParse(source, "v2.0.0")
	if newCommit == "" || newCommit == oldCommit {
		t.Fatalf("test needs a new revision: %s vs %s", oldCommit, newCommit)
	}

	run := func(args ...string) (string, error) {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"update"}, args...)...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		entries, stageErr := os.ReadDir(temp)
		if stageErr != nil || len(entries) != 0 {
			t.Fatalf("temporary preview files remain: %v %v", entries, stageErr)
		}
		return string(out), err
	}
	snapshot := func() []map[string]string {
		t.Helper()
		return []map[string]string{snapshotUpdateFiles(t, root), snapshotUpdateFiles(t, cache)}
	}
	before := snapshot()
	output, err := run("gitdep", "--dry-run")
	if err != nil || !strings.Contains(output, "1.0.0 @"+oldCommit+" -> 2.0.0 @"+newCommit) ||
		!strings.Contains(output, "Other dependency pins stay unchanged.") {
		t.Fatalf("unexpected preview: %v\n%s", err, output)
	}
	if after := snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatal("preview modified project files or cache")
	}

	// An unrelated package's incoming edge makes the selected update invalid.
	body := fmt.Sprintf("[package]\nname = \"other\"\nversion = \"1.0.0\"\n\n[dependencies]\ngitdep = { git = %q, version = \"^1.0.0\" }\n", source)
	if err := os.WriteFile(filepath.Join(other, manifestName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	before = snapshot()
	output, err = run("--dry-run", "--name", "gitdep")
	if err == nil || !strings.Contains(output, "app -> other -> gitdep requires \"^1.0.0\"; root pins 2.0.0") {
		t.Fatalf("expected version conflict with dependency chain: %v\n%s", err, output)
	}
	if after := snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatal("conflicting preview modified project files or cache")
	}
	if output, err := run("gitdep", "other", "--dry-run"); err == nil || !strings.Contains(output, "single valid dependency") {
		t.Fatalf("multiple names should be rejected: %v\n%s", err, output)
	}

	// Real update from the successful preview advances the exact Git pin and
	// leaves the other package's pin intact.
	if err := os.WriteFile(filepath.Join(other, manifestName), []byte("[package]\nname=\"other\"\nversion=\"1.0.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("gitdep"); err != nil {
		t.Fatalf("apply update: %v\n%s", err, out)
	}
	after, err := readLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if after.Dependencies["gitdep"].Rev != newCommit || after.Dependencies["other"] != lock.Dependencies["other"] {
		t.Fatalf("apply disagrees with preview: %+v", after.Dependencies)
	}
}

func snapshotUpdateFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	result := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			result[rel+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		result[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
