//go:build !windows

package main

import "Recurbate/manager"

// elsewhere the program serves the web page and opens it in a browser window
const hasNative = false

func nativeAlreadyRunning(string) bool { return false }

func nativeRun(*manager.Manager) {}
