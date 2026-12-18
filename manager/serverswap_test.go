package manager

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"Recurbate/engine"
)

func TestNearbyServers(t *testing.T) {
	near := func(host string, taken ...string) string {
		out := nearbyServers(host, taken)
		if len(out) > 5 {
			out = out[:5]
		}
		return strings.Join(out, " ")
	}
	if got := near("f44.mediafront.net"); got != "f43.mediafront.net f45.mediafront.net f42.mediafront.net f46.mediafront.net f41.mediafront.net" {
		t.Errorf("near f44: %s", got)
	}
	// N Rows Unique: with f44 and f45 taken, the search goes on from both ends of
	// that block (f43, f46, f42, f47 …), not from the row's own f45 (f46, f47 …)
	if got := near("f45.mediafront.net", "f44.mediafront.net"); got != "f43.mediafront.net f46.mediafront.net f42.mediafront.net f47.mediafront.net f41.mediafront.net" {
		t.Errorf("f44 and f45 taken: %s", got)
	}
	if got := near("f2.x.net"); strings.Contains(got, "f0.") || !strings.HasPrefix(got, "f1.x.net f3.x.net") {
		t.Errorf("near f2: %s (no f0 or below)", got)
	}
	// the leading zero stays: f07 works next to f06, f08 and f12 on the real site
	if got := near("f07.mediafront.net"); got != "f06.mediafront.net f08.mediafront.net f05.mediafront.net f09.mediafront.net f04.mediafront.net" {
		t.Errorf("near f07: %s", got)
	}
	if nearbyServers("127.0.0.1:80", nil) != nil {
		t.Error("a name without a number gave servers")
	}
	for typed, want := range map[string]string{"f42": "f42.mediafront.net", "f42.other.net": "f42.other.net", "127.0.0.1:9": "127.0.0.1:9"} {
		if got := serverHost(typed, "f44.mediafront.net"); got != want {
			t.Errorf("%s → %s, want %s", typed, got, want)
		}
	}
}

// otherServer is the fake site's server that is not host.
func (e *testEnv) otherServer(host string) string {
	for i := 0; i < 2; i++ {
		if h := strings.TrimPrefix(e.site.CDNURL(i), "http://"); h != host {
			return h
		}
	}
	return ""
}

// useFakeServers makes the servers next to one of the fake site's servers the other one.
func (e *testEnv) useFakeServers() {
	old := nearbyServers
	nearbyServers = func(host string, _ []string) []string { return []string{e.otherServer(host)} }
	e.t.Cleanup(func() { nearbyServers = old })
}

// Change server to… fetches the row's playlist from the server typed (no page
// read) and keeps it: Start reads a new playlist and switches back to it.
func TestChangeServerToKeepsThePickedServer(t *testing.T) {
	e := newTestEnv(t, "series", slowSite)
	e.setSettings(func(s *Settings) { s.AutoStart, s.FirstPieces = false, false })
	id := e.addVideos(2)[0]
	e.waitSettled()
	other := e.otherServer(e.item(id).Server)
	before := e.site.Resolves()
	if n, err := e.m.ChangeServer([]int64{id}, other); n != 1 || err != nil {
		t.Fatalf("changed %d rows: %v", n, err)
	}
	e.waitFor("the new server", func() bool { return e.item(id).Server == other && !e.busy(id) })
	if n := e.site.Resolves() - before; n != 0 {
		t.Errorf("read %d pages, want 0", n)
	}
	e.m.Start([]int64{id})
	e.waitComplete(id)
	if n := e.site.Resolves() - before; n != 1 {
		t.Errorf("read %d pages, want 1 (Start)", n)
	}
	if e.item(id).Server != other {
		t.Errorf("Start gave %s, want the picked %s", e.item(id).Server, other)
	}
	if want := e.site.Expected(2, "720p", 0, 60); !bytes.Equal(e.readDone(2), want) {
		t.Fatal("content differs")
	}
	if _, err := e.m.ChangeServer([]int64{id}, "bad name!"); err == nil {
		t.Error("a bad server name was taken")
	}
}

// Get playlist keeps the picked server, and leaves a downloading row alone.
func TestGetPlaylistKeepsThePickedServer(t *testing.T) {
	e := newTestEnv(t, "series", slowSite)
	e.setSettings(func(s *Settings) { s.AutoStart, s.FirstPieces = false, false })
	id := e.addVideos(2)[0]
	e.waitSettled()
	other := e.otherServer(e.item(id).Server)
	e.m.ChangeServer([]int64{id}, other)
	e.waitFor("the new server", func() bool { return e.item(id).Server == other && !e.busy(id) })
	before := e.site.Resolves()
	e.m.SaveM3U8([]int64{id})
	e.waitSettled()
	if n := e.site.Resolves() - before; n != 1 {
		t.Errorf("read %d pages, want 1", n)
	}
	if s := e.item(id).Server; s != other {
		t.Errorf("Get playlist gave %s, want the picked %s", s, other)
	}

	e.m.Start([]int64{id})
	e.waitStatus(id, StatusDownloading)
	before = e.site.Resolves()
	e.m.SaveM3U8([]int64{id})
	time.Sleep(300 * time.Millisecond)
	if n := e.site.Resolves() - before; n != 0 {
		t.Errorf("Get playlist read the page of a downloading row (%d reads)", n)
	}
	e.waitComplete(id)
}

// A server that does not answer leaves the row as it was.
func TestChangeServerToAServerThatFails(t *testing.T) {
	e := newTestEnv(t, "series", slowSite)
	e.setSettings(func(s *Settings) { s.AutoStart, s.FirstPieces = false, false })
	id := e.addVideos(2)[0]
	e.waitSettled()
	old := e.item(id).Server
	e.m.ChangeServer([]int64{id}, "127.0.0.1:1")
	e.waitSettled()
	if s := e.item(id).Server; s != old {
		t.Errorf("server %s, want still %s", s, old)
	}
}

// With Change Server Number ticked, Unique Servers (and its button) moves a
// repeating row to a nearby server instead of reading its page again.
func TestChangeServerNumberSwapsInsteadOfReading(t *testing.T) {
	e := newTestEnv(t, "hybrid", slowSite)
	e.useFakeServers()
	e.setSettings(func(s *Settings) { s.AutoStart, s.FirstPieces, s.UniqueSwap = false, false, true })
	ids := e.addVideos(2, 4) // the site gives both the same server
	e.waitSettled()
	if a, b := e.item(ids[0]).Server, e.item(ids[1]).Server; a == b {
		t.Errorf("both rows on %s", a)
	}
	if n := e.site.Resolves(); n != 2 {
		t.Errorf("read %d pages, want 2", n)
	}

	// the button too: rows added without the check, then the button with the box ticked
	e2 := newTestEnv(t, "hybrid", slowSite)
	e2.useFakeServers()
	e2.setSettings(func(s *Settings) { s.AutoStart, s.FirstPieces, s.UniqueServers = false, false, false })
	ids = e2.addVideos(2, 4)
	e2.waitSettled()
	e2.setSettings(func(s *Settings) { s.UniqueSwap = true })
	before := e2.site.Resolves()
	e2.m.ResetRepeatingServers()
	e2.waitUniquePass()
	if a, b := e2.item(ids[0]).Server, e2.item(ids[1]).Server; a == b {
		t.Errorf("button: both rows on %s", a)
	}
	if n := e2.site.Resolves() - before; n != 0 {
		t.Errorf("button: read %d pages, want 0", n)
	}
	e2.m.StartAll()
	e2.waitComplete(ids...)
	for _, v := range []int{2, 4} {
		if want := e2.site.Expected(v, "720p", 0, 60); !bytes.Equal(e2.readDone(v), want) {
			t.Fatalf("video %d is damaged", v)
		}
	}
}

// N Rows Unique (Group Split Videos on): a part is compared with the N parts
// above it in its group; a single row still only with the single row above it.
func TestNRowsUniqueInsideAGroup(t *testing.T) {
	part := func(id int64, n, server string) *Item {
		return &Item{ID: id, URL: "https://x/video/1/play", FileBase: "v" + n, Server: server, Active: true, Status: StatusPaused}
	}
	single := func(id int64, server string) *Item {
		return &Item{ID: id, URL: "https://x/video/" + server + "/play", FileBase: "s" + server, Server: server, Active: true, Status: StatusPaused}
	}
	a, b, c := single(1, "f30"), single(2, "f31"), part(3, "", "f44")
	d, e, f := part(4, "_01", "f45"), part(5, "_02", "f46"), single(6, "f32")
	m := &Manager{settings: Settings{GroupSplit: true, UniqueGroupRows: 2}, items: []*Item{a, b, c, d, e, f}}
	for _, tc := range []struct {
		it   *Item
		want string
	}{{e, "f45 f44"}, {d, "f44"}, {c, ""}, {f, "f31"}} {
		if got := strings.Join(m.aboveLocked(tc.it), " "); got != tc.want {
			t.Errorf("row %d compared with %q, want %q", tc.it.ID, got, tc.want)
		}
	}
	m.settings.UniqueGroupRows = 1
	if got := strings.Join(m.aboveLocked(e), " "); got != "f45" {
		t.Errorf("with 1: %q", got)
	}
	m.settings.GroupSplit, m.settings.UniqueGroupRows = false, 2 // no groups: the row above only
	if got := strings.Join(m.aboveLocked(e), " "); got != "f45" {
		t.Errorf("Group Split off: %q", got)
	}
	if DefaultSettings().UniqueGroupRows != 1 {
		t.Error("the default must be 1")
	}
}

// Each link remembers the servers that handed its video out and the ones that
// answered with an error (the newer answer wins), for all its parts. Every
// server that hands out a video is also added to the end of the Server List,
// which keeps its order and only grows by itself. Server Blocks saved by an
// older version are added to it.
func TestServerRanges(t *testing.T) {
	s := Settings{ServerList: []string{"f44, f01-f99"}, BadServers: []string{"F9-11"}}
	s.normalize()
	if n, l := len(s.ServerList), s.ServerList; n != 99 || l[0] != "f44" || l[1] != "f01" || l[2] != "f02" || l[98] != "f99" {
		t.Errorf("f01-f99 became %d names: %v", n, l)
	}
	if got := strings.Join(s.BadServers, " "); got != "f9 f10 f11" {
		t.Errorf("F9-11 became %q", got)
	}
}

func TestEachLinkRemembersItsServers(t *testing.T) {
	s := Settings{
		ServerList: []string{" F44.mediafront.net", "f41, f42", "f41"},
		OldBlocks:  [][]string{{"f42", "f43"}, {"f07"}},
		BadServers: []string{"f47, f46"},
	}
	s.normalize()
	if got := strings.Join(s.ServerList, " ") + " / " + strings.Join(s.BadServers, " "); got != "f44 f41 f42 f43 f07 / f46 f47" {
		t.Errorf("lists cleaned to %q", got)
	}
	if s.OldBlocks != nil || !DefaultSettings().UseServerList {
		t.Error("old blocks kept, or Use Server List off by default")
	}

	e := newTestEnv(t, "series", slowSite)
	e.setSettings(func(s *Settings) { s.AutoStart, s.FirstPieces = false, false })
	u := e.site.VideoURL(2)
	ids := e.add(`["`+u+`","0:00","0:20","2:00"]`, `["`+u+`","1:00","1:20","2:00"]`)
	e.waitSettled()
	own := e.item(ids[0]).Server
	main := strings.TrimPrefix(e.site.MainURL(), "http://") // answers 404 for a playlist
	e.m.ChangeServer(ids[:1], main)
	e.waitSettled()
	other := e.otherServer(own)
	e.m.ChangeServer(ids[:1], other)
	e.waitFor("the other server", func() bool { return e.item(ids[0]).Server == other && !e.busy(ids[0]) })
	e.m.mu.Lock()
	for _, it := range e.m.items { // both parts of the link know it
		if !has(it.ServersOK, serverName(own)) || !has(it.ServersOK, serverName(other)) || !has(it.ServersBad, serverName(main)) {
			t.Errorf("row %d: works %v, fails %v", it.ID, it.ServersOK, it.ServersBad)
		}
	}
	e.m.mu.Unlock()
	// the page read gave own, main failed (404), other worked: added in that order
	if st := e.m.Settings(); strings.Join(st.ServerList, " ") != serverName(own)+" "+serverName(other) || len(st.BadServers) != 0 {
		t.Errorf("Server List %v, Non-Working %v", st.ServerList, st.BadServers)
	}

	// a server typed into Non-Working Servers is not tried
	e2 := newTestEnv(t, "hybrid", slowSite)
	e2.useFakeServers()
	other = e2.otherServer(e2.site.ServerOf(2))
	e2.setSettings(func(s *Settings) {
		s.AutoStart, s.FirstPieces, s.UniqueSwap, s.BadServers = false, false, true, []string{other}
	})
	two := e2.addVideos(2, 4) // the site gives both the same server; the only other one does not work
	e2.waitSettled()
	if a, b := e2.item(two[0]).Server, e2.item(two[1]).Server; a != b {
		t.Errorf("the row moved to %s, which is on the non-working list", b)
	}
}

// An expired (410) or refused (403) playlist says nothing about the server:
// a server known to work for the link stays known.
func TestExpiredLinksDoNotMarkAServerBad(t *testing.T) {
	for _, code := range []int{410, 403} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		host := strings.TrimPrefix(srv.URL, "http://")
		it := &Item{URL: "https://x/video/1/play", ServersOK: []string{serverName(host)}}
		m := &Manager{items: []*Item{it}}
		res := &engine.Resolved{PlaylistURL: "http://f44.x.net/hls/u/2024-01-02,10-30/playlist.m3u8"}
		if _, err := m.fromServer(context.Background(), it, &engine.Env{}, res, host); err == nil {
			t.Fatalf("%d: no error", code)
		}
		srv.Close()
		if len(it.ServersBad) != 0 || !has(it.ServersOK, serverName(host)) {
			t.Errorf("%d: works %v, fails %v", code, it.ServersOK, it.ServersBad)
		}
	}
}

// With Use Server List on, the swap tries the servers known to work for the
// link first, then the servers on the Server List, then the rest, each nearest
// first. With it off there are no hints: every server, nearest first (a wide
// sweep). Never one that failed for the link or is on Non-Working Servers.
func TestSwapOrder(t *testing.T) {
	it := &Item{ServersOK: []string{"f22"}, ServersBad: []string{"f23"}}
	m := &Manager{settings: Settings{ServerList: []string{"f18", "f21", "f26"}, BadServers: []string{"f25"}, UseServerList: true}}
	swap := func() string {
		return strings.Join(m.swapCandidatesLocked(it, "f24.x.net", []string{"f24.x.net"}), " ")
	}
	got := swap()
	if want := "f22.x.net f26.x.net f21.x.net f18.x.net f27.x.net f20.x.net f28.x.net f19.x.net"; !strings.HasPrefix(got, want) {
		t.Errorf("list on: got %s, want it to start with %s", got, want)
	}
	m.settings.UseServerList = false
	off := swap()
	if want := "f22.x.net f26.x.net f21.x.net f27.x.net f20.x.net f28.x.net f19.x.net f29.x.net f18.x.net"; !strings.HasPrefix(off, want) {
		t.Errorf("list off: got %s, want it to start with %s", off, want)
	}
	for _, no := range []string{"f23.", "f25.", "f24."} {
		if strings.Contains(got, no) || strings.Contains(off, no) {
			t.Errorf("%s is tried: %s / %s", no, got, off)
		}
	}
}

// When no server avoids the N parts above (the video is on fewer servers than
// N + 1), the part avoids fewer of them, nearest kept, using servers known to
// work for the link: a 2-server video with N = 2 goes s0, s1, s0 instead of
// repeating the server of the part directly above.
func TestNRowsUniqueShrinksWhenNothingFits(t *testing.T) {
	e := newTestEnv(t, "series", slowSite)
	e.useFakeServers()
	e.setSettings(func(s *Settings) {
		s.AutoStart, s.FirstPieces, s.GroupSplit, s.UniqueSwap, s.UniqueGroupRows = false, false, true, true, 2
	})
	u := e.site.VideoURL(2)
	ids := e.add(`["`+u+`","0:00","0:20","2:00"]`, `["`+u+`","0:20","0:40","2:00"]`)
	e.waitSettled()
	s0, s1 := e.item(ids[0]).Server, e.item(ids[1]).Server
	if s0 == s1 {
		t.Fatalf("setup: the first two parts share %s", s0)
	}
	e.site.MoveVideos() // the site now gives the third part s1, the server of the part above it
	third := e.add(`["` + u + `","0:40","1:00","2:00"]`)[0]
	e.waitSettled()
	if got := e.item(third).Server; got != s0 {
		t.Errorf("third part on %s, want %s (s0, s1, s0)", got, s0)
	}
}

// Unknown servers are explored once per link: once a search found nothing,
// the link's other parts only try servers known to work for it. With Use
// Server List off (a wide sweep) every server is tried again.
func TestUnknownServersAreExploredOncePerLink(t *testing.T) {
	it := &Item{ServersOK: []string{"f22", "f24"}, Explored: true}
	m := &Manager{settings: Settings{ServerList: []string{"f21", "f24", "f26"}, UseServerList: true}}
	if got := strings.Join(m.swapCandidatesLocked(it, "f24.x.net", []string{"f24.x.net"}), " "); got != "f22.x.net" {
		t.Errorf("explored link tries %s, want only f22.x.net", got)
	}
	m.settings.UseServerList = false
	if got := m.swapCandidatesLocked(it, "f24.x.net", []string{"f24.x.net"}); len(got) < 10 {
		t.Errorf("list off: explored link tries only %v", got)
	}
}
