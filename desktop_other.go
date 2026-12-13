//go:build !windows

package main

import "fmt"

func runDesktop(_, _ string, _ func()) error {
	return fmt.Errorf("desktop host currently supports Windows; use --web on this platform")
}
func showError(error) {}
