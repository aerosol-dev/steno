//go:build !linux

package main

import "os"

func closeBarProcess() {
	os.Exit(0)
}
