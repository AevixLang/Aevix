package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOnlineStageSkipsLLVMWhenVerifiedPlanSaysItIsCached(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("uses a POSIX installer fixture")
	}
	work := t.TempDir()
	installer := filepath.Join(work, "fake-installer")
	script := `#!/bin/sh
set -eu
[ "$#" -gt 3 ]
case "$1" in
component-plan)
    cat "$STUB_COMPONENT_PLAN" ;;
stage-components)
    shift
    got_core=0
    got_llvm=0
    while [ "$#" -gt 1 ]; do
        case "$1" in
            --core) [ "$(cat "$2")" = 'core archive' ]; got_core=1 ;;
            --llvm) [ "$(cat "$2")" = 'LLVM archive' ]; got_llvm=1 ;;
        esac
        shift 2
    done
    printf 'core=%s llvm=%s\n' "$got_core" "$got_llvm" ;;
*) exit 7 ;;
esac
`
	if err := os.WriteFile(installer, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	planFile := filepath.Join(work, "plan.json")
	t.Setenv("STUB_COMPONENT_PLAN", planFile)
	v, target := "0.16.0", "linux-amd64"
	release := releaseAssets{Version: v, Target: target, SHA256: strings.Repeat("a", 64)}
	coreBytes, llvmBytes := []byte("core archive"), []byte("LLVM archive")
	llvmSHA := fmt.Sprintf("%x", sha256.Sum256(llvmBytes))
	plan := componentPlan{
		Schema: 1, Version: v, Target: target, FullSHA256: release.SHA256,
		Core: plannedAsset{"aevix-" + v + "-" + target + "-core.tar.gz", fmt.Sprintf("%x", sha256.Sum256(coreBytes)), int64(len(coreBytes))},
		LLVM: plannedAsset{"aevix-llvm-" + target + "-" + llvmSHA + ".tar.gz", llvmSHA, int64(len(llvmBytes))},
	}
	writePlan := func() {
		t.Helper()
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(planFile, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var requested []string
	address := releaseDownloadBase + "/v" + v + "/"
	sources := map[string][]byte{
		address + "aevix-components-" + target + ".json": []byte("fixture signed manifest"),
		address + "components-" + target + ".ed25519":    make([]byte, ed25519.SignatureSize),
		address + plan.Core.Asset:                        coreBytes, address + plan.LLVM.Asset: llvmBytes,
	}
	client := &http.Client{Transport: fakeReleaseTransport(func(req *http.Request) (*http.Response, error) {
		name := req.URL.String()
		b, ok := sources[name]
		if !ok {
			t.Fatalf("unexpected component download: %s", name)
		}
		requested = append(requested, name)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(b)), ContentLength: int64(len(b))}, nil
	})}
	var out bytes.Buffer
	run := func() error {
		out.Reset()
		requested = nil
		return preferredReleaseStage(client, client, filepath.Join(work, "lib", "aevix"), installer, release,
			make(ed25519.PublicKey, ed25519.PublicKeySize), &out, &out)
	}
	writePlan()
	if err := run(); err != nil || len(requested) != 3 || out.String() != "core=1 llvm=0\n" {
		t.Fatalf("cached install %s, requests=%v (%v)", out.String(), requested, err)
	}
	plan.NeedLLVM = true
	writePlan()
	if err := run(); err != nil || len(requested) != 4 || out.String() != "core=1 llvm=1\n" {
		t.Fatalf("fresh install %s, requests=%v (%v)", out.String(), requested, err)
	}
	plan.FullSHA256 = strings.Repeat("b", 64)
	writePlan()
	if err := run(); err == nil || len(requested) != 2 || !strings.Contains(err.Error(), "full release identity") {
		t.Fatalf("mismatched metadata was not rejected before downloading: %v (%v)", requested, err)
	}
}
