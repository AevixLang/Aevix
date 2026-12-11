package main

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func TestCompletionScriptsAndUsage(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		var script bytes.Buffer
		if err := printCompletions([]string{shell}, &script); err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(script.Bytes(), []byte("toolchain")) || !bytes.Contains(script.Bytes(), []byte("--dry-run")) {
			t.Fatalf("%s script omitted commands", shell)
		}
		if executable, err := exec.LookPath(shell); err == nil {
			cmd := exec.Command(executable, "-n")
			cmd.Stdin = bytes.NewReader(script.Bytes())
			if result, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s syntax: %v: %s", shell, err, result)
			}
		}
	}
	var out bytes.Buffer
	if err := printCompletions([]string{"fish"}, &out); err == nil || out.Len() != 0 {
		t.Fatal("unsupported shell returned a completion")
	}
	if err := printCompletions([]string{"--help"}, &out); err != nil || !strings.Contains(out.String(), "bash|zsh") {
		t.Fatalf("help: %s (%v)", out.String(), err)
	}
}

func TestBashCompletionFindsNestedAndVersionedCommands(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		return
	}
	var script bytes.Buffer
	if err := printCompletions([]string{"bash"}, &script); err != nil {
		t.Fatal(err)
	}
	script.WriteString(`
COMP_WORDS=(aevix +0.16.0 pkg cache cl); COMP_CWORD=4
_aevix_complete; printf '%s\n' "${COMPREPLY[@]}"
COMP_WORDS=(aevix pkg cache clean --dr); COMP_CWORD=4
_aevix_complete; printf '%s\n' "${COMPREPLY[@]}"
COMP_WORDS=(aevix build --mode rel); COMP_CWORD=3
_aevix_complete; printf '%s\n' "${COMPREPLY[@]}"
COMP_WORDS=(aevix run main.aev -- --s); COMP_CWORD=4
_aevix_complete; [[ ${#COMPREPLY[@]} == 0 ]]
`)
	cmd := exec.Command(bash)
	cmd.Stdin = &script
	if result, err := cmd.CombinedOutput(); err != nil || string(result) != "clean\n--dry-run\nrelease\n" {
		t.Fatalf("bash completion: %v: %s", err, result)
	}
}
