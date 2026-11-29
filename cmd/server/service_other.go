//go:build !windows

package main

import "fmt"

func isWindowsService() bool {
	return false
}

func runWindowsService() error {
	return fmt.Errorf("Windows Service hanya tersedia pada build Windows")
}
