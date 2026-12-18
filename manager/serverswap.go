package manager

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"Recurbate/crash"
	"Recurbate/engine"
)

// A video's playlist address can be fetched from another server by changing
// the server's name in it (f44.mediafront.net → f42.mediafront.net): that
// server then hands out the video, with no page read and no cookie. Change
// server to… and Change Server Number (Unique Servers) use it.

// serverNum splits a server name such as f44.mediafront.net into f, 44 and the rest.
var serverNum = regexp.MustCompile(`^([A-Za-z]+)(\d+)(\..+)$`)

// nearbyServers lists the servers to try instead of host (swapServer tries
// Tries of them):
// outward from the block of servers taken (host and the servers in taken that
// share its name), nearest first and the lower number first when two are as
// near. f44 alone → f43, f45, f42, f46 …; f44 and f45 taken → f43, f46, f42,
// f47 … A leading zero is kept (f07 → f06, f08). The tests swap it for the
// fake site's servers.
var nearbyServers = func(host string, taken []string) []string {
	p := serverNum.FindStringSubmatch(host)
	if p == nil {
		return nil
	}
	used := map[int]bool{}
	for _, h := range append([]string{host}, taken...) {
		if q := serverNum.FindStringSubmatch(h); q != nil && q[1] == p[1] && q[3] == p[3] {
			n, _ := strconv.Atoi(q[2])
			used[n] = true
		}
	}
	dist := func(k int) int { // to the nearest taken server
		d := -1
		for u := range used {
			if x := abs(k - u); d < 0 || x < d {
				d = x
			}
		}
		return d
	}
	var cand []int
	seen := map[int]bool{}
	for u := range used {
		for k := u - 50; k <= u+50; k++ { // as far as the most Tries can reach
			if k > 0 && !used[k] && !seen[k] {
				seen[k] = true
				cand = append(cand, k)
			}
		}
	}
	sort.Slice(cand, func(a, b int) bool {
		if da, db := dist(cand[a]), dist(cand[b]); da != db {
			return da < db
		}
		return cand[a] < cand[b]
	})
	out := make([]string, len(cand))
	for i, k := range cand {
		out[i] = fmt.Sprintf("%s%0*d%s", p[1], len(p[2]), k, p[3]) // f07 → f08, not f8
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// fromServer fetches the row's playlist (the address in res) from host
// instead. It fails unless the pieces then come from host.
func (m *Manager) fromServer(ctx context.Context, it *Item, env *engine.Env, res *engine.Resolved, host string) (*engine.Resolved, error) {
	u, err := url.Parse(res.PlaylistURL)
	if err != nil {
		return nil, err
	}
	u.Host = host
	r, err := engine.FromPlaylist(env, it.URL, u.String())
	if err == nil && r.Server != host {
		err = fmt.Errorf("%s did not hand out its own links", host)
	}
	var se *engine.StatusError
	m.mu.Lock()
	switch {
	case err == nil:
		m.noteLinkLocked(it.URL, host, true)
	// it does not have the video (404, 422); an expired or refused link (410, 403, 429) says nothing about the server
	case errors.As(err, &se) && (se.Code == 404 || se.Code == 422) || r != nil:
		m.noteLinkLocked(it.URL, host, false)
	}
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return r, nil
}

// serverName is how a server is written in the server lists: f44 for
// f44.mediafront.net (a name without a number as it is).
func serverName(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if p := serverNum.FindStringSubmatch(host); p != nil {
		return p[1] + p[2]
	}
	return host
}

// linkLocked is what the link of it knows, from all its parts (a part added
// later knows it too): the servers that handed out its video, the ones that
// answered it with an error, and whether it has been explored.
func (m *Manager) linkLocked(it *Item) (ok, bad []string, explored bool) {
	for _, o := range append([]*Item{it}, m.items...) {
		if o == it || o.URL == it.URL {
			ok, bad = append(ok, o.ServersOK...), append(bad, o.ServersBad...)
			explored = explored || o.Explored
		}
	}
	return cleanServers(ok), cleanServers(bad), explored
}

// noteLinkLocked remembers, for every part of the link, that host handed out
// its video (works) or answered it with an error; the newer answer wins. A
// server that works and is not on the Server List yet goes at its end.
func (m *Manager) noteLinkLocked(url, host string, works bool) {
	name := serverName(host)
	if name == "" {
		return
	}
	if works && !has(m.settings.ServerList, name) {
		m.settings.ServerList = append(m.settings.ServerList, name) // only ever added to; the person edits it in Settings
		if err := m.saveSettingsLocked(); err != nil {
			m.notifyLocked("error", "Could not save the Server List: "+err.Error())
		}
	}
	for _, it := range m.items {
		if it.URL != url {
			continue
		}
		add, drop := &it.ServersOK, &it.ServersBad
		if !works {
			add, drop = drop, add
		}
		if !has(*add, name) {
			*add = cleanServers(append(*add, name))
		}
		var keep []string
		for _, x := range *drop {
			if x != name {
				keep = append(keep, x)
			}
		}
		*drop = keep
	}
	m.changedLocked(true)
}

// serverLess orders server names by their letters, then by number (f7 < f12).
func serverLess(a, b string) bool {
	key := func(s string) (string, int) {
		i := strings.IndexFunc(s, func(r rune) bool { return r >= '0' && r <= '9' })
		if i < 0 {
			return s, -1
		}
		n, err := strconv.Atoi(s[i:])
		if err != nil {
			return s, -1
		}
		return s[:i], n
	}
	pa, na := key(a)
	pb, nb := key(b)
	if pa != pb {
		return pa < pb
	}
	return na < nb
}

// serverNames makes a server list tidy, keeping its order: names as serverName
// writes them (several may share an entry, split by commas or spaces), once each.
func serverNames(in []string) []string {
	var out []string
	for _, e := range in {
		for _, f := range strings.FieldsFunc(e, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' }) {
			for _, n := range serverRange(serverName(f)) {
				if n != "" && !has(out, n) && len(out) < 1000 {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

var serverSpan = regexp.MustCompile(`^([a-z]+)(\d+)-[a-z]*(\d+)$`)

// serverRange turns f01-f99 (or f01-99) into f01, f02, … f99, as wide as the
// first number (leading zeros kept); any other name stays as it is.
func serverRange(name string) []string {
	p := serverSpan.FindStringSubmatch(name)
	if p == nil {
		return []string{name}
	}
	a, _ := strconv.Atoi(p[2])
	b, _ := strconv.Atoi(p[3])
	if a > b {
		a, b = b, a
	}
	var out []string
	for i := a; i <= b && len(out) < 1000; i++ {
		out = append(out, fmt.Sprintf("%s%0*d", p[1], len(p[2]), i))
	}
	return out
}

// cleanServers is serverNames in number order (f7 before f12).
func cleanServers(in []string) []string {
	out := serverNames(in)
	sort.SliceStable(out, func(a, b int) bool { return serverLess(out[a], out[b]) })
	return out
}

// swapCandidatesLocked is the order Change Server Number tries servers in for
// it, now on current and not allowed on the servers in avoid: with Use Server
// List on, first the servers known to hand out its link's video, then those on
// the Server List, then the rest, each nearest first; once the link has been
// explored (a search found nothing), only the ones known to work for it. With
// it off, no hints: every server, nearest first (a wide sweep). Servers that
// answered the link with an error, and Non-Working Servers, are never tried.
func (m *Manager) swapCandidatesLocked(it *Item, current string, avoid []string) []string {
	ok, bad, explored := m.linkLocked(it)
	hints := m.settings.UseServerList
	var known, listed, rest []string
	for _, h := range nearbyServers(current, avoid) {
		n := serverName(h)
		switch {
		case has(avoid, h) || has(m.settings.BadServers, n) || has(bad, n):
		case hints && has(ok, n):
			known = append(known, h)
		case hints && has(m.settings.ServerList, n):
			listed = append(listed, h)
		default:
			rest = append(rest, h)
		}
	}
	if !hints {
		return rest
	}
	for _, n := range ok { // known to work but further away
		if h := serverHost(n, current); !has(known, h) && !has(avoid, h) && serverName(current) != n && !has(m.settings.BadServers, n) {
			known = append(known, h)
		}
	}
	if explored {
		return known
	}
	return append(append(known, listed...), rest...)
}

// swapServer (Change Server Number) tries up to Tries servers (see
// swapCandidatesLocked) and returns the playlist of the first that serves it.
// When none does, the link counts as explored, and the row avoids fewer of the
// servers above it (avoid is nearest first), down to the one directly above,
// with the servers known to work for the link: a video on fewer servers than
// N Rows Unique asks for still goes round the ones it has.
func (m *Manager) swapServer(ctx context.Context, it *Item, env *engine.Env, res *engine.Resolved, avoid []string) (*engine.Resolved, error) {
	err := fmt.Errorf("no server near %s to try", res.Server)
	m.mu.Lock()
	cand := m.swapCandidatesLocked(it, res.Server, avoid)
	tries := m.settings.UniqueTries
	m.mu.Unlock()
	if len(cand) > tries {
		cand = cand[:tries]
	}
	for _, h := range cand {
		r, ferr := m.fromServer(ctx, it, env, res, h)
		if ferr == nil {
			return r, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		err = ferr
	}
	m.mu.Lock()
	for _, o := range m.items { // nothing new to find: the link's other parts use what is known
		if o.URL == it.URL && !o.Explored {
			o.Explored = true
			m.changedLocked(true)
		}
	}
	m.mu.Unlock()
	for k := len(avoid) - 1; k >= 1; k-- {
		a := avoid[:k]
		if !has(a, res.Server) {
			return res, nil // the server it has is fine now
		}
		m.mu.Lock()
		cand := m.swapCandidatesLocked(it, res.Server, a)
		m.mu.Unlock()
		if len(cand) > tries { // with Use Server List off these are not only the known ones
			cand = cand[:tries]
		}
		for _, h := range cand { // with the list on, only known servers: the link is explored
			r, ferr := m.fromServer(ctx, it, env, res, h)
			if ferr == nil {
				return r, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
	}
	return nil, err
}

// validServer is what Change server to… accepts: f42, or a full server name.
var validServer = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,99}$`)

// serverHost is the full name of the server typed for a row now on current:
// f42 keeps the rest of current's name (f42.mediafront.net); a name with a dot
// or a port is used as it is.
func serverHost(typed, current string) string {
	if strings.ContainsAny(typed, ".:") {
		return typed
	}
	if i := strings.IndexByte(current, '.'); i > 0 {
		return typed + current[i:]
	}
	return typed
}

// ChangeServer is right-click → Change server to…: the rows fetch their
// playlist from that server instead and keep it: after a new playlist (Start,
// Start all, Force start) they switch back to it, and Unique Servers leaves
// them alone (Reset server forgets it). Rows that are downloading, being read
// or finished, and rows without a playlist, are skipped. It returns how many
// rows it tries.
func (m *Manager) ChangeServer(ids []int64, server string) (int, error) {
	server = strings.TrimSpace(server)
	if !validServer.MatchString(server) {
		return 0, errors.New("type a server such as f42")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	type job struct {
		it     *Item
		ctx    context.Context
		cancel context.CancelFunc
		res    *engine.Resolved
	}
	var jobs []job
	for _, it := range m.selectedLocked(ids) {
		if it.busy || it.res == nil || it.Status == StatusResolving || it.Status == StatusDownloading || it.Status == StatusComplete {
			continue
		}
		ctx, cancel := context.WithCancel(m.rootCtx)
		it.cancel, it.busy, it.preResolving = cancel, true, true
		jobs = append(jobs, job{it, ctx, cancel, it.res})
	}
	m.changedLocked(false)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer crash.Recover("server change", nil)
		changed := 0
		for _, j := range jobs {
			host := serverHost(server, j.res.Server)
			var r *engine.Resolved
			err := crash.Do(fmt.Sprintf("server change of row %d", j.it.ID), func() (err error) {
				r, err = m.fromServer(j.ctx, j.it, m.envFor(j.ctx, j.it, false), j.res, host)
				return err
			})
			j.cancel()
			m.mu.Lock()
			it := j.it
			it.busy, it.preResolving, it.cancel = false, false, nil
			switch {
			case it.recat != nil && !it.removed:
				m.applyRecategoryLocked(it, *it.recat)
			case it.removed:
				m.cleanupRemovedLocked(it)
			case err == nil:
				it.res, it.Pin = r, host
				setServer(it, r.Server)
				changed++
			case !isCancel(err):
				m.notifyLocked("error", fmt.Sprintf("%s: could not change the server to %s: %v", displayName(it), host, err))
			}
			m.changedLocked(true)
			m.kick()
			m.mu.Unlock()
		}
		if changed > 0 {
			m.mu.Lock()
			m.notifyLocked("info", fmt.Sprintf("Changed the server of %d row(s) to %s.", changed, server))
			m.mu.Unlock()
		}
	}()
	return len(jobs), nil
}
