package main

import (
	"os"
	"reflect"
	"testing"
)

func TestNativeSignatureContract(t *testing.T) {
	got, err := parseNativeSignature("sum_values", "\"i64(i32, f64)\"")
	want := nativeSignature{Params: []string{"i32", "f64"}, Result: "i64"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v, want %+v", got, err, want)
	}
	for _, spec := range [][2]string{
		{"main", "\"i64()\""}, {"aevix_fake", "\"i64()\""}, {"-someflag", "\"i64()\""},
		{"sum_values", "\"i64(string)\""}, {"sum_values", "\"pointer(i64)\""},
		{"sum_values", "\"i64(void)\""}, {"sum_values", "\"i64(i64,)\""},
		{"sum_values", "\"i64(i64)extra\""}, {"sum_values", "null"},
	} {
		if _, err := parseNativeSignature(spec[0], spec[1]); err == nil {
			t.Errorf("accepted %q %q", spec[0], spec[1])
		}
	}
	noArgs, err := parseNativeSignature("native_finish", "\"void()\"")
	if err != nil {
		t.Fatal(err)
	}
	flags, err := writeNativeSignatures(t.TempDir(), map[string]nativeSignature{"native_finish": noArgs})
	if err != nil || len(flags) != 2 || flags[0] != "--native-signatures" {
		t.Fatalf("wrong sidecar flags %v: %v", flags, err)
	}
	body, err := os.ReadFile(flags[1])
	if err != nil || string(body) != "{\"native_finish\":{\"params\":[],\"result\":\"void\"}}" {
		t.Fatalf("wrong sidecar: %s (%v)", body, err)
	}
}

func TestNativeManifestSection(t *testing.T) {
	cfg, err := parseProjectManifest([]byte("[build]\nlink_files = [\"calc.o\"]\n[native]\ncalc_sum = \"i64(i32, i64)\"\n"))
	want := nativeSignature{Params: []string{"i32", "i64"}, Result: "i64"}
	if err != nil || !reflect.DeepEqual(cfg.signatures["calc_sum"], want) || len(cfg.linkFiles) != 1 {
		t.Fatalf("bad manifest: %+v: %v", cfg, err)
	}
	for _, spec := range []string{
		"[native]\nmain = \"i32()\"",
		"[native]\nduplicate = \"i32()\"\nduplicate = \"i64()\"",
		"[native]\nnot_a_type = \"i64(string)\"",
		"[native]\n[native]",
	} {
		if _, err := parseProjectManifest([]byte(spec)); err == nil {
			t.Errorf("accepted invalid native section %q", spec)
		}
	}
}
