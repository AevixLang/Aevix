package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) (runErr error) {
	flags := flag.NewFlagSet("aevix-family", flag.ContinueOnError)
	var flagOutput bytes.Buffer
	flags.SetOutput(&flagOutput)
	diagnostics := flags.String("diagnostics", "text", "Diagnostic format: text or json")
	defer func() {
		if runErr != nil {
			writeDiagnostic(stderr, runErr, *diagnostics == "json")
		}
	}()
	contractFile := flags.String("contract", "", "Versioned interface JSON file")
	inputFile := flags.String("input", "", "Typed call JSON file")
	moduleFile := flags.String("module", "", "Native Aevix module")
	aevix := flags.String("aevix", "aevix", "Path or command name of the Aevix CLI")
	recoverFile := flags.String("recover", "", "Recover a call from exact generated Aevix source")
	format := flags.Bool("format", false, "Validate and print canonical call JSON")
	emit := flags.Bool("emit", false, "Print generated Aevix source")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			_, err = io.Copy(stderr, &flagOutput)
			return err
		}
		return issue("E_USAGE", "", "", err.Error())
	}
	if *diagnostics != "text" && *diagnostics != "json" {
		return issue("E_USAGE", "", "", "expected -diagnostics text or json")
	}
	if flags.NArg() != 0 || *contractFile == "" || (!*format && *moduleFile == "") ||
		(*inputFile == "") == (*recoverFile == "") ||
		(*emit && (*recoverFile != "" || *format)) || (*format && *recoverFile != "") {
		return issue("E_USAGE", "", "", "provide -contract and either -input -format, -module -input (optionally -emit), or -module -recover")
	}

	var c contract
	if err := readJSON(*contractFile, &c); err != nil {
		return err
	}
	records, err := c.validate(*contractFile)
	if err != nil {
		return err
	}
	if *format {
		return formatProfile(stdout, *inputFile, c, records)
	}
	module, err := filepath.Abs(*moduleFile)
	if err != nil {
		return issue("E_INPUT", *moduleFile, "", err.Error())
	}
	var generated string
	var prepared []argumentValue
	if *inputFile != "" {
		var input call
		if err := readJSON(*inputFile, &input); err != nil {
			return err
		}
		if c.Version == 2 {
			prepared, err = prepareCall(c, input, *inputFile, records)
		} else {
			generated, err = translate(c, input, *inputFile, module, records)
		}
		if err != nil {
			return err
		}
	}
	cli, err := exec.LookPath(*aevix)
	if err != nil {
		return issue("E_TOOLCHAIN", *aevix, "", err.Error())
	}
	cli, err = filepath.Abs(cli)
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
	frontend, err := frontendFor(cli)
	if err != nil {
		return issue("E_TOOLCHAIN", cli, "", err.Error())
	}
	var verifiedBorrowed string
	if c.Version == 2 {
		verifiedBorrowed, err = verifyBorrowedModule(frontend, module, dir, c)
		if err != nil {
			return err
		}
	} else if err := verifyNative(frontend, module, filepath.Join(dir, "native.json"), c); err != nil {
		return err
	}
	var nativeErrors bytes.Buffer
	nativeStderr := stderr
	if *diagnostics == "json" {
		nativeStderr = &nativeErrors
	}
	source := filepath.Join(dir, "bridge.aev")
	checkedSource := func(generated string) error {
		if err := os.WriteFile(source, []byte(generated), 0o600); err != nil {
			return issue("E_IO", source, "", err.Error())
		}
		check := exec.Command(cli, "check", source)
		check.Stderr = nativeStderr
		if err := check.Run(); err != nil {
			return childIssue(module, err, &nativeErrors)
		}
		return nil
	}
	if *recoverFile != "" {
		var input call
		if c.Version == 2 {
			input, err = recoverBorrowed(c, verifiedBorrowed, *recoverFile)
		} else {
			input, err = recoverCall(frontend, *recoverFile, filepath.Join(dir, "bridge.json"), module, c, records)
		}
		if err != nil {
			return err
		}
		if c.Version == 2 {
			value, err := prepareBorrowed(input.Arguments[0], *recoverFile)
			if err != nil {
				return err
			}
			if err := checkedSource(emitBorrowed(c, verifiedBorrowed, value)); err != nil {
				return err
			}
		}
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(input)
	}
	if c.Version == 2 {
		generated = emitBorrowed(c, verifiedBorrowed, prepared[0])
	}
	if *emit {
		if err := checkedSource(generated); err != nil {
			return err
		}
		_, err := io.WriteString(stdout, generated)
		return err
	}
	if err := os.WriteFile(source, []byte(generated), 0o600); err != nil {
		return issue("E_IO", source, "", err.Error())
	}
	program := exec.Command(cli, "run", source)
	program.Stdout, program.Stderr = stdout, nativeStderr
	if err := program.Run(); err != nil {
		return childIssue(module, err, &nativeErrors)
	}
	return nil
}
