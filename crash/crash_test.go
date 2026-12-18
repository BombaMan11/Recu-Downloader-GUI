package crash

import (
	"os"
	"runtime/debug"
	"strings"
	"testing"
)

func TestCrash(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { debug.SetCrashOutput(nil, debug.CrashOptions{}) }) // lets go of crash.log so the folder can go
	if grew, _ := Start(dir); grew {
		t.Fatal("first start reported a crash")
	}

	// a panic in a job becomes its error, is logged, and doesn't count as closing unexpectedly
	err := Do("test job", func() error { var m map[string]int; m["x"] = 1; return nil })
	if err == nil || !strings.Contains(err.Error(), "crash.log") {
		t.Fatalf("panic not turned into an error: %v", err)
	}
	if err := Do("fine job", func() error { return nil }); err != nil {
		t.Fatalf("no panic, yet error %v", err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "panic in test job") || !strings.Contains(string(data), "goroutine") {
		t.Fatalf("crash.log lacks the panic and stack:\n%s", data)
	}
	if grew, _ := Start(dir); grew {
		t.Fatal("a recovered panic was reported as a crash")
	}

	// something the runtime wrote while dying (simulated) is noticed at the next start, once
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	f.WriteString("fatal error: concurrent map writes\n")
	f.Close()
	if grew, _ := Start(dir); !grew {
		t.Fatal("crash.log grew but no crash reported")
	}
	if grew, _ := Start(dir); grew {
		t.Fatal("the same crash reported twice")
	}
}
