//go:build darwin || linux

package main

import (
	"os"
	"syscall"
)

func trustedRootOwner(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0 && info.Mode().Perm()&0022 == 0
}
