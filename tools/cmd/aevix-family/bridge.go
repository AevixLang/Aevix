package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const moduleAlias = "family_native"
const nativeASTSchema = 8

type nativeField struct {
	Name  string `json:"name"`
	Type  string `json:"var_type"`
	IsRef bool   `json:"is_ref"`
}

type nativeDeclaration struct {
	Kind       string          `json:"type"`
	Name       string          `json:"name"`
	Line       int             `json:"line"`
	Column     int             `json:"col"`
	Fields     []nativeField   `json:"fields"`
	Parameters []nativeField   `json:"params"`
	Result     string          `json:"return_type"`
	Value      json.RawMessage `json:"value"`
	Body       json.RawMessage `json:"body"`
}

func readNativeAST(frontend, module, astFile string) ([]nativeDeclaration, error) {
	cmd := exec.Command(frontend, module, "-o", astFile, "--parse-only")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, issue("E_NATIVE_PARSE", module, "", fmt.Sprintf("%v: %s", err, strings.TrimSpace(string(out))))
	}
	data, err := os.ReadFile(astFile)
	if err != nil {
		return nil, issue("E_TOOLCHAIN", module, "", err.Error())
	}
	var ast struct {
		Version int                 `json:"schemaVersion"`
		Body    []nativeDeclaration `json:"body"`
	}
	if err := json.Unmarshal(data, &ast); err != nil || ast.Version != nativeASTSchema {
		return nil, issue("E_TOOLCHAIN", module, "", fmt.Sprintf("expected a native frontend emitting AST schema %d", nativeASTSchema))
	}
	return ast.Body, nil
}

func verifyNative(frontend, module, astFile string, c contract) error {
	body, err := readNativeAST(frontend, module, astFile)
	if err != nil {
		return err
	}
	records := make(map[string]nativeDeclaration)
	functions := make(map[string]nativeDeclaration)
	for _, decl := range body {
		switch decl.Kind {
		case "StructDecl":
			if _, exists := records[decl.Name]; exists {
				return declarationIssue(module, decl, "duplicate native struct")
			}
			records[decl.Name] = decl
		case "FuncDecl":
			if _, exists := functions[decl.Name]; exists {
				return declarationIssue(module, decl, "duplicate native function")
			}
			functions[decl.Name] = decl
		}
	}
	for _, r := range c.Records {
		decl, ok := records[r.Name]
		if !ok {
			return issue("E_NATIVE_CONTRACT", module, "", "missing struct "+r.Name)
		}
		if !sameBindings(decl.Fields, r.Fields) {
			return declarationIssue(module, decl, "struct "+r.Name+" differs from the interface")
		}
	}
	decl, ok := functions[c.Function.Name]
	if !ok {
		return issue("E_NATIVE_CONTRACT", module, "", "missing function "+c.Function.Name)
	}
	if decl.Result != c.Function.Result || !sameBindings(decl.Parameters, c.Function.Parameters) {
		return declarationIssue(module, decl, "function "+decl.Name+" differs from the interface")
	}
	return nil
}

func declarationIssue(file string, decl nativeDeclaration, message string) error {
	return sourceIssue("E_NATIVE_CONTRACT", file, decl.Line, decl.Column, message)
}

func sameBindings(native []nativeField, declared []binding) bool {
	if len(native) != len(declared) {
		return false
	}
	for i, field := range native {
		if field.Name != declared[i].Name || field.Type != declared[i].Type || field.IsRef {
			return false
		}
	}
	return true
}

func qualified(name string) string {
	if scalar(name) {
		return name
	}
	return moduleAlias + "." + name
}

func renderScalar(value json.RawMessage, kind, file, path string) (string, error) {
	source := strings.TrimSpace(string(value))
	if kind == "bool" {
		if source == "true" || source == "false" {
			return source, nil
		}
		return "", issue("E_TYPE", file, path, "expected a JSON boolean")
	}
	width, signed := integerWidth(kind)
	if signed {
		n, err := strconv.ParseInt(source, 10, width)
		if err == nil {
			return strconv.FormatInt(n, 10), nil
		}
	} else {
		n, err := strconv.ParseUint(source, 10, width)
		if err == nil {
			return strconv.FormatUint(n, 10), nil
		}
	}
	return "", issue("E_TYPE", file, path, "expected an integer in the range of "+kind)
}

type argumentValue struct {
	source string
	json   json.RawMessage
}

func prepareValue(value json.RawMessage, kind, file, path string, records map[string]record) (argumentValue, error) {
	if scalar(kind) {
		source, err := renderScalar(value, kind, file, path)
		return argumentValue{source, json.RawMessage(source)}, err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(value, &values); err != nil || values == nil {
		return argumentValue{}, issue("E_TYPE", file, path, "expected a JSON object for "+kind)
	}
	record := records[kind]
	fields := make([]string, 0, len(record.Fields))
	for _, field := range record.Fields {
		v, ok := values[field.Name]
		if !ok {
			return argumentValue{}, issue("E_TYPE", file, path+"/"+field.Name, "missing field")
		}
		init, err := renderScalar(v, field.Type, file, path+"/"+field.Name)
		if err != nil {
			return argumentValue{}, err
		}
		values[field.Name] = json.RawMessage(init)
		fields = append(fields, field.Name+": "+init)
	}
	if len(values) != len(fields) {
		return argumentValue{}, issue("E_TYPE", file, path, "unexpected record fields")
	}
	canonical, err := json.Marshal(values)
	return argumentValue{qualified(kind) + " { " + strings.Join(fields, ", ") + " }", canonical}, err
}

func prepareCall(c contract, input call, file string, records map[string]record) ([]argumentValue, error) {
	if input.Version != c.Version {
		return nil, issue("E_VERSION", file, "#/interface_version", "call and interface versions differ")
	}
	if len(input.Arguments) != len(c.Function.Parameters) {
		return nil, issue("E_TYPE", file, "#/arguments", "argument count differs from the interface")
	}
	if c.Version == 2 {
		value, err := prepareBorrowed(input.Arguments[0], file)
		return []argumentValue{value}, err
	}
	values := make([]argumentValue, len(input.Arguments))
	for i, parameter := range c.Function.Parameters {
		value, err := prepareValue(input.Arguments[i], parameter.Type, file, fmt.Sprintf("#/arguments/%d", i), records)
		if err != nil {
			return nil, err
		}
		values[i] = value
	}
	return values, nil
}

func translate(c contract, input call, file, module string, records map[string]record) (string, error) {
	values, err := prepareCall(c, input, file, records)
	if err != nil {
		return "", err
	}
	// Import paths use the Aevix string lexer and forward slashes on every host.
	module = filepath.ToSlash(module)
	module = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n", "\r", "\\r", "\t", "\\t").Replace(module)
	var source strings.Builder
	fmt.Fprintf(&source, "import \"%s\" as %s;\n\n", module, moduleAlias)
	args := make([]string, len(input.Arguments))
	for i, parameter := range c.Function.Parameters {
		args[i] = fmt.Sprintf("argument_%d", i)
		fmt.Fprintf(&source, "let %s: %s = %s;\n", args[i], qualified(parameter.Type), values[i].source)
	}
	fmt.Fprintf(&source, "let result: %s = %s.%s(%s);\n",
		qualified(c.Function.Result), moduleAlias, c.Function.Name, strings.Join(args, ", "))
	if scalar(c.Function.Result) {
		source.WriteString("print result;\n")
	} else {
		for _, field := range records[c.Function.Result].Fields {
			fmt.Fprintf(&source, "print result.%s;\n", field.Name)
		}
	}
	return source.String(), nil
}

// The CLI path must already identify the executable rather than an install
// launcher symlink. Bundled tools are siblings of that exact version.
func frontendFor(cli string) (string, error) {
	frontend := "aevix-frontend"
	if runtime.GOOS == "windows" {
		frontend += ".exe"
	}
	dir := filepath.Dir(cli)
	if filepath.Base(dir) == "bin" {
		root := filepath.Dir(dir)
		marker := filepath.Join(root, "share", "aevix", "install.json")
		info, err := os.Lstat(marker)
		switch {
		case err == nil:
			if !info.Mode().IsRegular() || info.Size() > 4096 {
				return "", fmt.Errorf("invalid installation manifest: %s", marker)
			}
			if err := requireUnredirected(marker); err != nil {
				return "", err
			}
			data, err := os.ReadFile(marker)
			if err != nil {
				return "", err
			}
			var install struct {
				Schema  int    `json:"schema"`
				Version string `json:"version"`
				Target  string `json:"target"`
			}
			if err := json.Unmarshal(data, &install); err != nil || install.Schema != 1 ||
				install.Version == "" || install.Target != runtime.GOOS+"-"+runtime.GOARCH {
				return "", fmt.Errorf("invalid installation manifest: %s", marker)
			}
			bundled := filepath.Join(root, "libexec", "aevix", frontend)
			if err := requireUnredirected(bundled); err != nil {
				return "", err
			}
			return executableFrontend(bundled)
		case !errors.Is(err, os.ErrNotExist):
			return "", fmt.Errorf("read installation manifest: %w", err)
		}
	}
	return executableFrontend(filepath.Join(dir, "backend", "build", frontend))
}

func requireUnredirected(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if resolved != path {
		return fmt.Errorf("unexpected symlink in installation component: %s", path)
	}
	return nil
}

func executableFrontend(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0) {
		return "", fmt.Errorf("native frontend is not executable: %s", path)
	}
	return path, nil
}
