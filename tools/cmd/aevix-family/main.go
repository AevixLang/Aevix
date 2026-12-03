package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("aevix-family", flag.ContinueOnError)
	flags.SetOutput(stderr)
	contractFile := flags.String("contract", "", "Versioned interface JSON file")
	inputFile := flags.String("input", "", "Typed call JSON file")
	moduleFile := flags.String("module", "", "Native Aevix module")
	aevix := flags.String("aevix", "aevix", "Path or command name of the Aevix CLI")
	recoverFile := flags.String("recover", "", "Recover a call from exact generated Aevix source")
	emit := flags.Bool("emit", false, "Print generated Aevix source")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *contractFile == "" || *moduleFile == "" ||
		(*inputFile == "") == (*recoverFile == "") || (*emit && *recoverFile != "") {
		return fmt.Errorf("E_USAGE: provide -contract, -module and either -input (optionally -emit) or -recover")
	}

	var c contract
	if err := readJSON(*contractFile, &c); err != nil {
		return err
	}
	records, err := c.validate(*contractFile)
	if err != nil {
		return err
	}
	module, err := filepath.Abs(*moduleFile)
	if err != nil {
		return issue("E_INPUT", *moduleFile, "", err.Error())
	}
	var generated string
	if *inputFile != "" {
		var input call
		if err := readJSON(*inputFile, &input); err != nil {
			return err
		}
		generated, err = translate(c, input, *inputFile, module, records)
		if err != nil {
			return err
		}
	}
	cli, err := exec.LookPath(*aevix)
	if err != nil {
		return issue("E_TOOLCHAIN", *aevix, "", err.Error())
	}
	cli, err = filepath.EvalSymlinks(cli)
	if err != nil {
		return issue("E_TOOLCHAIN", *aevix, "", err.Error())
	}
	dir, err := os.MkdirTemp("", "aevix-family-")
	if err != nil {
		return issue("E_IO", "", "", err.Error())
	}
	defer os.RemoveAll(dir)
	frontend := frontendFor(cli)
	if err := verifyNative(frontend, module, filepath.Join(dir, "native.json"), c); err != nil {
		return err
	}
	if *recoverFile != "" {
		input, err := recoverCall(frontend, *recoverFile, filepath.Join(dir, "bridge.json"), module, c, records)
		if err != nil {
			return err
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(input)
	}
	source := filepath.Join(dir, "bridge.aev")
	if err := os.WriteFile(source, []byte(generated), 0o600); err != nil {
		return issue("E_IO", source, "", err.Error())
	}
	if *emit {
		check := exec.Command(cli, "check", source)
		check.Stderr = stderr
		if err := check.Run(); err != nil {
			return issue("E_AEVIX", module, "", err.Error())
		}
		_, err := io.WriteString(stdout, generated)
		return err
	}
	program := exec.Command(cli, "run", source)
	program.Stdout, program.Stderr = stdout, stderr
	if err := program.Run(); err != nil {
		return issue("E_AEVIX", module, "", err.Error())
	}
	return nil
}
