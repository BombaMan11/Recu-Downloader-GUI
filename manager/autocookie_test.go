package manager

import (
	"strings"
	"testing"
	"time"
)

// Auto Import Cookies from Clipboard: with it on (and the link listener off), a
// copy that starts with cf_clearance= becomes the cookie at once, with a
// "cookie" notice; other copies, and copies made while it is off, do nothing.
func TestAutoImportCookieFromClipboard(t *testing.T) {
	m, err := New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	m.listenEvery = 5 * time.Millisecond
	cb := &clip{}
	m.SetClipboard(cb.source())
	m.Run()
	t.Cleanup(m.Shutdown)
	cookie := func() string { return m.Settings().Cookie }
	before := cookie()

	cb.copy("cf_clearance=while-off")
	time.Sleep(60 * time.Millisecond)
	if cookie() != before {
		t.Fatal("imported while switched off")
	}

	s := m.Settings()
	s.AutoCookie = true
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond) // what was copied before it was switched on is not used
	if cookie() != before {
		t.Fatal("imported the copy made before it was switched on")
	}
	cb.copy("just some text")
	cb.copy("  cf_clearance=abc123; other=1  ")
	deadline := time.Now().Add(3 * time.Second)
	for cookie() != "cf_clearance=abc123; other=1" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := cookie(); got != "cf_clearance=abc123; other=1" {
		t.Fatalf("cookie %q", got)
	}
	found := false
	for _, n := range m.Snapshot().Notices {
		if n.Level == "cookie" && strings.Contains(n.Text, "Cookie") {
			found = true
		}
	}
	if !found {
		t.Errorf("no cookie notice: %+v", m.Snapshot().Notices)
	}
	if !m.Snapshot().AutoCookie {
		t.Error("the window is not told the toggle is on")
	}

	// Cookie Keywords: a copy that starts with any of them counts; cf_clearance= no longer does once it is left out
	s = m.Settings()
	s.CookieKeys = []string{" session_id= ", "", "__ddg="}
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	if got := m.Settings().CookieKeys; strings.Join(got, "|") != "session_id=|__ddg=" {
		t.Fatalf("keywords not cleaned: %q", got)
	}
	cb.copy("cf_clearance=not-any-more")
	cb.copy("__ddg=xyz; a=b")
	deadline = time.Now().Add(3 * time.Second)
	for cookie() != "__ddg=xyz; a=b" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := cookie(); got != "__ddg=xyz; a=b" {
		t.Fatalf("keyword cookie %q", got)
	}

	// an empty list goes back to the default
	s = m.Settings()
	s.CookieKeys = nil
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	if got := m.Settings().CookieKeys; strings.Join(got, "|") != "cf_clearance=" {
		t.Errorf("empty list kept: %q", got)
	}
}
