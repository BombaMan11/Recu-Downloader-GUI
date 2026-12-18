package ui

// What the table shows, worked out from a manager snapshot: the status text of a row, Group Split Videos (the parts
// of one link as one row), the column sorts (view only; the queue keeps its own order), Search Names, and the
// number formats. Ported from the web page's app.js; nothing here touches Windows, so it is tested on its own.

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"Recurbate/manager"
)

// Columns, left to right (manager.ColumnKeys has the same keys)
const (
	colAct = iota
	colNum
	colName
	colStatus
	colProgress
	colSpeed
	colEta
	colSize
	colFull
	colServer
	colExpires
	colCategory
	colStart
	colEnd
	colDuration
	numCols
)

var colTitles = [numCols]string{"", "#", "Name", "Status", "Progress", "Speed", "Time left", "Size", "Full size", "Server", "Expires", "Category", "Start", "End", "Duration"}

// default widths at 96 DPI; Name (0) takes what is left until a column is resized
var defaultWidths = [numCols]int{36, 42, 0, 136, 116, 80, 80, 76, 84, 84, 112, 96, 84, 84, 88}

func rightAligned(col int) bool {
	switch col {
	case colNum, colSpeed, colEta, colSize, colFull, colExpires, colStart, colEnd, colDuration:
		return true
	}
	return false
}

// ---------- status ----------

// status is how a row's Status cell reads: its words, its kind (colour), a Next/#n tag and a detail after it
type status struct {
	label, kind, pill, detail string
}

var queuePill = regexp.MustCompile(`^(Next|#\d+)$`)

func statusOf(it manager.ItemView) status {
	switch it.Status {
	case "paused":
		return status{label: "Paused", kind: "paused"}
	case "queued":
		if !it.Active {
			return status{label: "Inactive", kind: "inactive"}
		}
		if it.Detail != "" {
			return status{label: it.Detail, kind: "working"}
		}
		s := status{label: "Waiting", kind: "queued"}
		if queuePill.MatchString(it.Hint) {
			s.pill = it.Hint
		}
		return s
	case "resolving":
		return status{label: orStr(it.Detail, "Getting playlist"), kind: "working"}
	case "downloading":
		return status{label: "Downloading", kind: "downloading", detail: it.Detail}
	case "complete":
		if it.Detail != "" {
			return status{label: it.Detail, kind: "working"}
		}
		return status{label: "Finished", kind: "complete"}
	case "error":
		return status{label: "Error: " + orStr(it.Error, "failed"), kind: "error"}
	}
	return status{label: it.Status, kind: "queued"}
}

func orStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// statusBoxes are the groups of the Status sort, as Settings shows them
var statusBoxes = map[string]string{
	"downloading": "Downloading/Converting", "error": "Error", "finished": "Finished",
	"checking": "Checking Server", "waiting": "Waiting", "paused": "Paused", "inactive": "Inactive",
}

var defaultStatusOrder = []string{"downloading", "error", "finished", "checking", "waiting", "paused", "inactive"}

func statusGroup(it manager.ItemView) string {
	kind := statusOf(it).kind
	switch {
	case it.Status == "downloading" || it.Status == "complete" && it.Detail != "":
		return "downloading"
	case it.Status == "complete":
		return "finished"
	case kind == "working":
		return "checking"
	case kind == "queued":
		return "waiting"
	}
	return kind // inactive, paused, error
}

func statusRank(it manager.ItemView, order []string) int {
	if len(order) == 0 {
		order = defaultStatusOrder
	}
	g := statusGroup(it)
	for i, k := range order {
		if k == g {
			return i
		}
	}
	return len(order)
}

// ---------- formats ----------

func fmtBytes(n int64) string {
	if n <= 0 {
		return ""
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%d %s", int64(math.Round(v)), units[i])
	case v >= 100:
		return fmt.Sprintf("%.0f %s", v, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

func fmtSpeed(n float64) string {
	if n <= 0 {
		return ""
	}
	return fmtBytes(int64(n)) + "/s"
}

// fmtClock: seconds as hh:mm:ss, blank when not known yet (negative)
func fmtClock(s float64) string {
	if s < 0 {
		return ""
	}
	t := int64(math.Round(s))
	return fmt.Sprintf("%02d:%02d:%02d", t/3600, t/60%60, t%60)
}

// fmtExpires: when a playlist's links run out, in local time, "Expired …" once past; blank when not known
func fmtExpires(sec int64, now time.Time) string {
	if sec <= 0 {
		return ""
	}
	t := time.Unix(sec, 0).Local()
	s := t.Format("Jan 2, 15:04")
	if t.Before(now) {
		return "Expired " + s
	}
	return s
}

func fmtEta(s float64) string {
	if math.IsInf(s, 0) || math.IsNaN(s) || s <= 0 {
		return ""
	}
	t := int64(math.Round(s))
	if t < 60 {
		return fmt.Sprintf("%ds", t)
	}
	m := t / 60
	if m < 60 {
		return fmt.Sprintf("%dm %02ds", m, t%60)
	}
	h := m / 60
	if h < 24 {
		return fmt.Sprintf("%dh %02dm", h, m%60)
	}
	return fmt.Sprintf("%dd %dh", h/24, h%24)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// ---------- the rows shown ----------

// entry is one row of the table: a download, or a group (Group Split Videos) standing for all its parts
type entry struct {
	it    manager.ItemView // a group's summary is filled in here
	ids   []int64          // the downloads it stands for
	q     int              // place in the queue (the # column, 0-based)
	group string           // the link of a group row, "" otherwise
	part  bool             // a part shown under its open group
	open  bool             // a group whose parts are shown
	parts int              // a group: how many parts
	done  int              // a group: how many are finished
	lead  manager.ItemView // a group: the part whose status it shows
	rank  int              // a group: its Status sort rank
}

func (e *entry) isGroup() bool { return e.group != "" }

// sortState is the column the view is sorted by (none = the queue order); dir 1 = A to Z / smallest first
type sortState struct {
	col int // -1 = none
	dir int
}

// textCol: columns that sort as text start A to Z, the rest largest first
func textCol(col int) bool {
	return col == colName || col == colStatus || col == colServer || col == colCategory
}

func sortable(col int) bool { return col >= colName }

// sortValue is what a row sorts by in col: a number or a text; ok false = nothing to compare (it goes last)
func sortValue(e *entry, col int, order []string) (num float64, text string, ok bool) {
	it := e.it
	pos := func(v float64) (float64, string, bool) { return v, "", v >= 0 }
	switch col {
	case colName:
		return 0, it.Name, it.Name != ""
	case colStatus:
		if e.isGroup() {
			return float64(e.rank), "", true
		}
		return float64(statusRank(it, order)), "", true
	case colProgress:
		if it.Status == "complete" {
			return 100, "", true
		}
		return pos(it.Percent)
	case colSpeed:
		if it.Status != "downloading" {
			return 0, "", false
		}
		return pos(it.Speed)
	case colEta:
		if it.Status != "downloading" {
			return 0, "", false
		}
		return pos(it.EtaSec)
	case colSize:
		return pos(float64(it.Bytes))
	case colFull:
		return pos(float64(it.FullSize))
	case colServer:
		return 0, it.Server, it.Server != ""
	case colExpires:
		return float64(it.Expires), "", it.Expires > 0
	case colCategory:
		return 0, it.CategoryName, it.CategoryName != ""
	case colStart:
		return pos(it.StartSec)
	case colEnd:
		return pos(it.EndSec)
	case colDuration:
		return pos(it.DurSec)
	}
	return 0, "", false
}

func sortEntries(list []*entry, s sortState, order []string) {
	if s.col < 0 || !sortable(s.col) {
		return
	}
	type keyed struct {
		e    *entry
		n    float64
		t    string
		ok   bool
		text bool
	}
	ks := make([]keyed, len(list))
	for i, e := range list {
		n, t, ok := sortValue(e, s.col, order)
		ks[i] = keyed{e, n, t, ok, s.col != colStatus && textCol(s.col)}
	}
	sort.SliceStable(ks, func(i, j int) bool {
		a, b := ks[i], ks[j]
		if a.ok != b.ok {
			return a.ok // nothing to compare always goes last
		}
		if a.ok {
			c := 0
			if a.text {
				c = natCompare(a.t, b.t)
			} else if a.n < b.n {
				c = -1
			} else if a.n > b.n {
				c = 1
			}
			if c != 0 {
				return c*s.dir < 0
			}
		}
		return a.e.q < b.e.q
	})
	for i := range ks {
		list[i] = ks[i].e
	}
}

// natCompare compares like the page's Intl.Collator({numeric: true, sensitivity: 'base'}): case ignored, runs of
// digits by their value (name_2 before name_10)
func natCompare(a, b string) int {
	ar, br := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	i, j := 0, 0
	for i < len(ar) && j < len(br) {
		if unicode.IsDigit(ar[i]) && unicode.IsDigit(br[j]) {
			si, sj := i, j
			for i < len(ar) && unicode.IsDigit(ar[i]) {
				i++
			}
			for j < len(br) && unicode.IsDigit(br[j]) {
				j++
			}
			x, y := strings.TrimLeft(string(ar[si:i]), "0"), strings.TrimLeft(string(br[sj:j]), "0")
			if len(x) != len(y) {
				return cmpInt(len(x), len(y))
			}
			if x != y {
				return strings.Compare(x, y)
			}
			continue
		}
		if ar[i] != br[j] {
			return cmpInt(int(ar[i]), int(br[j]))
		}
		i++
		j++
	}
	return cmpInt(len(ar)-i, len(br)-j)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

var partSuffix = regexp.MustCompile(`_\d{2}$`)

// groupSummary sums up the parts of one link into the row that stands for them
func groupSummary(link string, parts []manager.ItemView, order []string) *entry {
	base := partSuffix.ReplaceAllString(parts[0].Name, "")
	name := base
	for _, p := range parts {
		if p.Name != base && !strings.HasPrefix(p.Name, base+"_") {
			name = parts[0].Name
			break
		}
	}
	finished := func(p manager.ItemView) bool { return p.Status == "complete" && p.Detail == "" }
	var left, running []manager.ItemView
	for _, p := range parts {
		if !finished(p) {
			left = append(left, p)
		}
		if p.Status == "downloading" {
			running = append(running, p)
		}
	}
	pool := left
	if len(pool) == 0 {
		pool = parts
	}
	lead := pool[0]
	for _, p := range pool[1:] {
		if statusRank(p, order) < statusRank(lead, order) {
			lead = p
		}
	}
	done := len(parts) - len(left)
	s := manager.ItemView{URL: link, Name: name, Status: lead.Status, Server: ""}
	switch {
	case done == len(parts):
		s.Status = "complete"
	case len(running) > 0:
		s.Status = "downloading"
	}
	var wsum, psum float64
	cats := map[string]bool{}
	allFull, allDur := true, true
	var starts, ends []float64
	s.EtaSec = -1
	for _, p := range parts {
		w := 1.0
		if p.DurSec > 0 {
			w = p.DurSec
		}
		pct := math.Max(0, p.Percent)
		if p.Status == "complete" {
			pct = 100
		}
		wsum += w
		psum += w * pct
		if p.Bytes > 0 {
			s.Bytes += p.Bytes
		}
		if p.FullSize > 0 {
			s.FullSize += p.FullSize
		} else {
			allFull = false
		}
		if p.DurSec > 0 {
			s.DurSec += p.DurSec
		} else {
			allDur = false
		}
		cats[p.CategoryName] = true
		if p.Expires > 0 && (s.Expires == 0 || p.Expires < s.Expires) {
			s.Expires = p.Expires // the part whose links run out first
		}
		if p.StartSec >= 0 {
			starts = append(starts, p.StartSec)
		}
		if p.EndSec >= 0 {
			ends = append(ends, p.EndSec)
		}
	}
	s.Percent = psum / wsum
	for _, p := range running {
		s.Speed += p.Speed
		s.EtaSec = math.Max(s.EtaSec, math.Max(p.EtaSec, 0))
	}
	if !allFull {
		s.FullSize = 0
	}
	if !allDur {
		s.DurSec = -1
	}
	if len(cats) == 1 {
		for c := range cats {
			s.CategoryName = c
		}
	}
	s.StartSec, s.EndSec = -1, -1
	if len(starts) > 0 {
		s.StartSec = minOf(starts)
	}
	if len(ends) > 0 {
		s.EndSec = maxOf(ends)
	}
	ids := make([]int64, len(parts))
	for i, p := range parts {
		ids[i] = p.ID
	}
	return &entry{it: s, ids: ids, group: link, parts: len(parts), done: done, lead: lead, rank: statusRank(lead, order)}
}

func minOf(v []float64) float64 {
	m := v[0]
	for _, x := range v[1:] {
		m = math.Min(m, x)
	}
	return m
}

func maxOf(v []float64) float64 {
	m := v[0]
	for _, x := range v[1:] {
		m = math.Max(m, x)
	}
	return m
}

// buildView works out the rows shown, top to bottom: rows and groups (sorted as one), with the parts of open
// groups under them. search (lower case) keeps rows whose name has it; a group keeps only its matching parts.
func buildView(snap *manager.Snapshot, s sortState, search string, open map[string]bool) []*entry {
	order := snap.StatusOrder
	byLink := map[string][]int{}
	if snap.GroupSplit {
		for i, it := range snap.Items {
			byLink[it.URL] = append(byLink[it.URL], i)
		}
	}
	has := func(it manager.ItemView) bool {
		return search == "" || strings.Contains(strings.ToLower(it.Name), search)
	}
	var units []*entry
	partsOf := map[*entry][]*entry{}
	seen := map[string]bool{}
	for q, it := range snap.Items {
		idx := byLink[it.URL]
		if len(idx) < 2 {
			if has(it) {
				units = append(units, &entry{it: it, ids: []int64{it.ID}, q: q})
			}
			continue
		}
		if seen[it.URL] {
			continue
		}
		seen[it.URL] = true
		var all []manager.ItemView
		var shown []*entry
		for _, i := range idx {
			p := snap.Items[i]
			all = append(all, p)
			if has(p) {
				shown = append(shown, &entry{it: p, ids: []int64{p.ID}, q: i, part: true})
			}
		}
		if len(shown) == 0 {
			continue
		}
		g := groupSummary(it.URL, all, order)
		g.q = q
		// a group stands for the parts shown; it sums up all of them
		g.ids = g.ids[:0]
		for _, p := range shown {
			g.ids = append(g.ids, p.it.ID)
		}
		g.open = open[it.URL]
		if s.col >= 0 {
			sortEntries(shown, s, order)
		} else {
			sort.SliceStable(shown, func(i, j int) bool {
				if c := natCompare(shown[i].it.Name, shown[j].it.Name); c != 0 {
					return c < 0
				}
				return shown[i].q < shown[j].q
			})
		}
		partsOf[g] = shown
		units = append(units, g)
	}
	sortEntries(units, s, order)
	out := make([]*entry, 0, len(snap.Items))
	for _, u := range units {
		out = append(out, u)
		if u.open {
			out = append(out, partsOf[u]...)
		}
	}
	return out
}

// shownIDs: every download shown, top to bottom, the parts of closed groups included
func shownIDs(view []*entry) []int64 {
	var ids []int64
	for _, e := range view {
		if e.part {
			continue // its group already counted it
		}
		ids = append(ids, e.ids...)
	}
	return ids
}

// extendedLink is the ["link","start","end","length"] line Copy extended link puts on the clipboard; a row whose
// length is not known stays a plain link
func extendedLink(it manager.ItemView) string {
	if it.EndSec < 0 {
		return it.URL
	}
	t := func(s float64) string { return strings.TrimPrefix(fmtClock(s), "0") }
	f := []string{it.URL, t(it.StartSec), t(it.EndSec)}
	if it.VideoSec > 0 {
		f = append(f, t(it.VideoSec))
	}
	q := make([]string, len(f))
	for i, s := range f {
		q[i] = fmt.Sprintf("%q", s)
	}
	return "[" + strings.Join(q, ",") + "]"
}

// serverHue gives every server its own colour, spread around the colour wheel in order of appearance
func serverHue(index int) float64 {
	return math.Mod(float64(index)*137.508+212, 360)
}

// hsl turns hue (0-360), saturation and lightness (0-1) into r, g, b
func hsl(h, s, l float64) (byte, byte, byte) {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g = c, x
	case h < 120:
		r, g = x, c
	case h < 180:
		g, b = c, x
	case h < 240:
		g, b = x, c
	case h < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	to := func(v float64) byte { return byte(math.Round((v + m) * 255)) }
	return to(r), to(g), to(b)
}

// mergeListened puts the links the listener found that the box does not have yet under the last line of box
func mergeListened(box string, fresh []string) (string, bool) {
	box = strings.ReplaceAll(box, "\r\n", "\n")
	have := map[string]bool{}
	for _, l := range strings.Split(box, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			have[l] = true
		}
	}
	var add []string
	for _, u := range fresh {
		if !have[u] {
			have[u] = true
			add = append(add, u)
		}
	}
	if len(add) == 0 {
		return box, false
	}
	cur := strings.TrimRightFunc(box, unicode.IsSpace)
	if cur != "" {
		cur += "\n"
	}
	return cur + strings.Join(add, "\n") + "\n", true
}

// keepBadLines keeps only the lines of text the add problems name ("line N: ..."), so they can be fixed; when a
// problem is not about a line, ok is false and the box is left alone
func keepBadLines(text string, problems []string) (string, bool) {
	re := regexp.MustCompile(`^line (\d+):`)
	bad := map[int]bool{}
	for _, p := range problems {
		m := re.FindStringSubmatch(p)
		if m == nil {
			return text, false
		}
		var n int
		fmt.Sscan(m[1], &n)
		bad[n] = true
	}
	var out []string
	for i, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if bad[i+1] {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n"), true
}
