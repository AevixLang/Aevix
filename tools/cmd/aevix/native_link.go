package main

import (
	"debug/elf"
	"debug/macho"
	"fmt"
	"io"
	"os"
	"runtime"
)

// Accept object containers rather than letting an .o or .a suffix select
// arbitrary linker scripts or thin archives with external file references.
func validateNativeLinkFile(path, extension string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	if extension == ".a" {
		var signature [8]byte
		if _, err := io.ReadFull(file, signature[:]); err != nil || string(signature[:]) != "!<arch>\n" {
			return fmt.Errorf("expected a regular static archive (thin archives and linker scripts are not supported)")
		}
		return nil
	}
	switch runtime.GOOS {
	case "linux":
		object, err := elf.NewFile(file)
		if err != nil || object.Type != elf.ET_REL {
			return fmt.Errorf("expected a relocatable ELF object")
		}
		if runtime.GOARCH == "amd64" && object.Machine != elf.EM_X86_64 ||
			runtime.GOARCH == "arm64" && object.Machine != elf.EM_AARCH64 {
			return fmt.Errorf("ELF object has the wrong architecture for %s", runtime.GOARCH)
		}
	case "darwin":
		object, err := macho.NewFile(file)
		if err != nil || object.Type != macho.TypeObj {
			return fmt.Errorf("expected a relocatable Mach-O object")
		}
		if runtime.GOARCH == "arm64" && object.Cpu != macho.CpuArm64 ||
			runtime.GOARCH == "amd64" && object.Cpu != macho.CpuAmd64 {
			return fmt.Errorf("Mach-O object has the wrong architecture for %s", runtime.GOARCH)
		}
	}
	return nil
}
