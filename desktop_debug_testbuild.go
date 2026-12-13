//go:build windows && desktoptest

package main

// Only the native UI test build exposes a loopback DevTools port.
func desktopDebugArgs() []string { return []string{"--remote-debugging-port=9337"} }
