//go:build !darwin && !linux

package main

import "errors"

func execCompiler(_ string, _ []string) error {
	return errors.New("the installed launcher supports macOS and Linux")
}
