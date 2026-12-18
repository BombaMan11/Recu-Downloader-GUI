//go:build windows

package main

import (
	"os"

	"Recurbate/launch"
	"Recurbate/manager"
	"Recurbate/ui"
)

// the native window (package ui) replaces the browser window on Windows
const hasNative = true

// nativeAlreadyRunning shows the running copy's window and reports true when there is one
func nativeAlreadyRunning(base string) bool {
	exe, _ := os.Executable()
	return ui.AlreadyRunning(base, exe)
}

func nativeRun(mgr *manager.Manager) {
	ui.Run(ui.Options{
		Manager:       mgr,
		Tag:           tag,
		OpenFolder:    launch.OpenFolder,
		RevealFile:    launch.RevealFile,
		PickFolder:    launch.PickFolder,
		ReadClipboard: launch.ReadClipboard,
	})
}
