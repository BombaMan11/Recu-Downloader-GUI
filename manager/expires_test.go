package manager

import (
	"testing"
	"time"
)

// The Expires column shows when a row's playlist links run out (their
// expires= time); none for a row without a playlist.
func TestRowsShowWhenTheirLinksExpire(t *testing.T) {
	e := newTestEnv(t, "series", slowSite)
	e.setSettings(func(s *Settings) { s.AutoStart, s.FirstPieces = false, false })
	id := e.addVideos(2)[0]
	e.waitSettled()
	exp := e.item(id).Expires
	if in := time.Until(time.Unix(exp, 0)); in < 30*time.Minute || in > 30*24*time.Hour { // the fake site's links last an hour
		t.Errorf("expires %d is %v from now", exp, in)
	}
	e.m.ResetServer([]int64{id})
	e.m.mu.Lock()
	e.m.items[0].res = nil
	e.m.mu.Unlock()
	if got := e.item(id).Expires; got != 0 {
		t.Errorf("a row without a playlist shows %d", got)
	}
}

// A column layout saved before the Expires column existed keeps its widths.
func TestOldColumnLayoutGetsTheNewColumn(t *testing.T) {
	old := map[string]int{}
	for _, k := range ColumnKeys {
		if k != "expires" {
			old[k] = 111
		}
	}
	got := cleanColumnWidths(old)
	if got["name"] != 111 || got["expires"] < minColumnWidth {
		t.Errorf("widths %v", got)
	}
}
