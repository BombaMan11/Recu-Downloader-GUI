package ui

import (
	"strings"
	"testing"
	"time"

	"Recurbate/manager"
)

func TestFormats(t *testing.T) {
	cases := map[string]string{
		fmtBytes(0): "", fmtBytes(512): "512 B", fmtBytes(1536): "1.5 KiB", fmtBytes(300 << 20): "300 MiB",
		fmtClock(-1): "", fmtClock(3725): "01:02:05",
		fmtEta(0): "", fmtEta(42): "42s", fmtEta(125): "2m 05s", fmtEta(7380): "2h 03m", fmtEta(90000): "1d 1h",
		fmtSpeed(2048): "2.0 KiB/s",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// Expires: local time, "Expired …" once past; a group shows the part whose links run out first; rows with no time
// sort last
func TestExpires(t *testing.T) {
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.Local)
	if s := fmtExpires(0, now); s != "" {
		t.Errorf("no time: %q", s)
	}
	if s := fmtExpires(now.Add(time.Hour).Unix(), now); s != "Dec 17, 13:00" {
		t.Errorf("ahead: %q", s)
	}
	if s := fmtExpires(now.Add(-time.Hour).Unix(), now); s != "Expired Dec 17, 11:00" {
		t.Errorf("past: %q", s)
	}
	g := groupSummary("l", []manager.ItemView{{Name: "a", Expires: 300}, {Name: "a_01", Expires: 0}, {Name: "a_02", Expires: 200}}, nil)
	if g.it.Expires != 200 {
		t.Errorf("group expires %d", g.it.Expires)
	}
	list := []*entry{{it: manager.ItemView{Expires: 0}, q: 0}, {it: manager.ItemView{Expires: 500}, q: 1}, {it: manager.ItemView{Expires: 100}, q: 2}}
	sortEntries(list, sortState{colExpires, 1}, nil)
	if list[0].it.Expires != 100 || list[1].it.Expires != 500 || list[2].it.Expires != 0 {
		t.Errorf("sort: %d %d %d", list[0].it.Expires, list[1].it.Expires, list[2].it.Expires)
	}
}

func TestNatCompare(t *testing.T) {
	if natCompare("name_2", "name_10") >= 0 || natCompare("B", "a") <= 0 || natCompare("abc", "ABC") != 0 || natCompare("a", "ab") >= 0 {
		t.Fatal("natural order is wrong")
	}
}

func TestStatusOf(t *testing.T) {
	if s := statusOf(manager.ItemView{Status: "queued", Active: true, Hint: "Next"}); s.label != "Waiting" || s.pill != "Next" {
		t.Errorf("waiting: %+v", s)
	}
	if s := statusOf(manager.ItemView{Status: "queued", Active: false}); s.kind != "inactive" {
		t.Errorf("inactive: %+v", s)
	}
	if s := statusOf(manager.ItemView{Status: "error", Error: "410"}); s.label != "Error: 410" {
		t.Errorf("error: %+v", s)
	}
}

func view(items ...manager.ItemView) *manager.Snapshot {
	return &manager.Snapshot{Items: items, GroupSplit: true, StatusOrder: defaultStatusOrder}
}

func item(id int64, url, name, status string, pct float64) manager.ItemView {
	return manager.ItemView{ID: id, URL: url, Name: name, Status: status, Percent: pct, Active: true, StartSec: 0, EndSec: -1, DurSec: -1}
}

func TestGroupsSortAndSearch(t *testing.T) {
	snap := view(
		item(1, "u1", "zeta", "queued", 0),
		item(2, "u2", "clip_01", "complete", 100),
		item(3, "u2", "clip", "downloading", 50),
		item(4, "u3", "alpha", "paused", 10),
	)
	v := buildView(snap, sortState{col: -1}, "", map[string]bool{})
	if len(v) != 3 || !v[1].isGroup() || v[1].it.Name != "clip" || v[1].parts != 2 || v[1].done != 1 || v[1].it.Status != "downloading" {
		t.Fatalf("group: %+v", v[1])
	}
	if got := v[1].it.Percent; got != 75 {
		t.Errorf("group percent %v, want 75", got)
	}
	v = buildView(snap, sortState{col: -1}, "", map[string]bool{"u2": true})
	if len(v) != 5 || v[2].it.Name != "clip" || v[3].it.Name != "clip_01" || !v[2].part {
		t.Fatalf("open group parts in name order: %v %v", v[2].it.Name, v[3].it.Name)
	}
	v = buildView(snap, sortState{col: colName, dir: 1}, "", map[string]bool{})
	if v[0].it.Name != "alpha" || v[2].it.Name != "zeta" {
		t.Errorf("name sort: %s %s %s", v[0].it.Name, v[1].it.Name, v[2].it.Name)
	}
	v = buildView(snap, sortState{col: colProgress, dir: -1}, "", map[string]bool{})
	if v[0].it.Name != "clip" || v[2].it.Name != "zeta" {
		t.Errorf("progress sort, largest first: %s %s %s", v[0].it.Name, v[1].it.Name, v[2].it.Name)
	}
	v = buildView(snap, sortState{col: -1}, "_01", map[string]bool{})
	if len(v) != 1 || len(v[0].ids) != 1 || v[0].ids[0] != 2 {
		t.Errorf("search keeps only the matching part: %+v", v)
	}
	if ids := shownIDs(buildView(snap, sortState{col: -1}, "", nil)); len(ids) != 4 {
		t.Errorf("shown ids %v", ids)
	}
}

func TestExtendedLink(t *testing.T) {
	it := manager.ItemView{URL: "https://x/video/1/play", StartSec: 3300, EndSec: 4200, VideoSec: 5400}
	if got := extendedLink(it); got != `["https://x/video/1/play","0:55:00","1:10:00","1:30:00"]` {
		t.Errorf("got %s", got)
	}
	if got := extendedLink(manager.ItemView{URL: "u", EndSec: -1}); got != "u" {
		t.Errorf("unknown length: %s", got)
	}
}

func TestListenedAndBadLines(t *testing.T) {
	got, ok := mergeListened("a\r\nb\r\n", []string{"b", "c"})
	if !ok || got != "a\nb\nc\n" {
		t.Errorf("merge: %q", got)
	}
	if _, ok := mergeListened("a\n", []string{"a"}); ok {
		t.Error("nothing new must not change the box")
	}
	kept, ok := keepBadLines("one\ntwo\nthree", []string{"line 2: bad", "line 3: bad"})
	if !ok || kept != "two\nthree" {
		t.Errorf("bad lines: %q", kept)
	}
	if _, ok := keepBadLines("x", []string{"already in the list"}); ok {
		t.Error("a problem without a line keeps the box")
	}
	if !strings.HasPrefix(plural(2, "row", "rows"), "2 rows") {
		t.Error("plural")
	}
}
