//go:build !darwin && !linux

package main

import "os"

func trustedRootOwner(os.FileInfo) bool { return false }
