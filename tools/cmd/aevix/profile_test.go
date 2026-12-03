package main

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestBuildProfileOptions(t *testing.T) {
	options, err := parseBuildFlags([]string{"example.aev", "--sos", "--profile", "demo profile.profdata"})
	if err != nil {
		t.Fatal(err)
	}
	if options.source != "example.aev" || !options.sos || options.profile.generate ||
		!filepath.IsAbs(options.profile.use) || filepath.Base(options.profile.use) != "demo profile.profdata" {
		t.Fatalf("unexpected build options: %+v", options)
	}
	args := []string{"-passes=default<O2>"}
	want := []string{args[0], "-pgo-kind=pgo-instr-use-pipeline", "-profile-file=" + options.profile.use}
	if got := options.profile.optimizeArgs(args); !reflect.DeepEqual(got, want) {
		t.Fatalf("optimization arguments = %q, want %q", got, want)
	}
}

func TestBuildProfileOptionsRejectInvalidFlags(t *testing.T) {
	for _, args := range [][]string{
		{"example.aev", "--profile"},
		{"example.aev", "--profile", "--sos"},
		{"example.aev", "--profile-generate", "--profile", "example.profdata"},
	} {
		if _, err := parseBuildFlags(args); err == nil {
			t.Errorf("parseBuildFlags(%q) accepted invalid arguments", args)
		}
	}
}
