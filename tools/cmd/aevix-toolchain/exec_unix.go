//go:build darwin || linux

package main

import (
	"os"
	"syscall"
)

func execCompiler(executable string, args []string) error {
	return syscall.Exec(executable, append([]string{executable}, args...), os.Environ())
}
