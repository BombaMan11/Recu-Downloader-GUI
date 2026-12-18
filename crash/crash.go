// Package crash keeps a bug from closing the program: a panic in a goroutine or the window is written to crash.log and
// the program carries on, and a fatal crash (one Go can't recover from) is written there too, so the next start can say so.
package crash

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	mu   sync.Mutex
	path string // crash.log; "" until Start
)

// Start sends fatal crashes to crash.log in dir and reports whether that log grew since the last start, which means the
// program closed unexpectedly. The size it last knew is kept in crash.log.size.
func Start(dir string) (grew bool, logPath string) {
	mu.Lock()
	defer mu.Unlock()
	path = filepath.Join(dir, "crash.log")
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644); err == nil {
		debug.SetCrashOutput(f, debug.CrashOptions{}) // it keeps its own copy of the handle
		f.Close()
	}
	size := sizeOf(path)
	if old, err := os.ReadFile(path + ".size"); err == nil {
		known, _ := strconv.ParseInt(strings.TrimSpace(string(old)), 10, 64)
		grew = size > known
	}
	remember(size)
	return grew, path
}

// Log writes a recovered panic r, with the stack, to crash.log; it reports whether there was one
func Log(what string, r any) bool {
	if r == nil {
		return false
	}
	log.Printf("panic in %s: %v (details in crash.log)", what, r)
	mu.Lock()
	defer mu.Unlock()
	if path == "" {
		return true
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644); err == nil {
		fmt.Fprintf(f, "%s panic in %s (recovered, the program carried on): %v\n%s\n", time.Now().Format("2006-01-02 15:04:05"), what, r, debug.Stack())
		f.Close()
	}
	remember(sizeOf(path)) // caught and survived: not a reason for the "closed unexpectedly" notice
	return true
}

// Recover is deferred at the top of a goroutine: a panic is logged, and *err (when err isn't nil) becomes an error saying so
func Recover(what string, err *error) {
	if r := recover(); Log(what, r) && err != nil {
		*err = fmt.Errorf("internal error (%v); details are in crash.log", r)
	}
}

// Do runs f; a panic in it is logged and returned as an error
func Do(what string, f func() error) (err error) {
	defer Recover(what, &err)
	return f()
}

func sizeOf(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
}

func remember(size int64) {
	os.WriteFile(path+".size", []byte(strconv.FormatInt(size, 10)), 0644)
}
