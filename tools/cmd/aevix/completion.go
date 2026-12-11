package main

import (
	"embed"
	"errors"
	"fmt"
	"io"
)

//go:embed completions/aevix.bash completions/aevix.zsh
var completionScripts embed.FS

func printCompletions(args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, "usage: aevix completions bash|zsh")
		return err
	}
	if len(args) != 1 || args[0] != "bash" && args[0] != "zsh" {
		return errors.New("usage: aevix completions bash|zsh")
	}
	script, err := completionScripts.ReadFile("completions/aevix." + args[0])
	if err != nil {
		return err
	}
	_, err = out.Write(script)
	return err
}
