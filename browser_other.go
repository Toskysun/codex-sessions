//go:build !windows

package main

import (
	"os/exec"
	"runtime"
)

func openBrowser(address string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, address).Run()
}
