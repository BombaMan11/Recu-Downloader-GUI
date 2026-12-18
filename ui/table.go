//go:build windows

package ui

// The download table: an owner-data list view whose rows and header are drawn here. The selection is kept as a set
// of download ids (rows move and regroup on every update); a group row stands for all its parts.

import (
	"fmt"
	"strings"
	"time"
	"unsafe"

	"Recurbate/crash"
	"Recurbate/manager"
)

const (
	rowH       = 30
	headerH    = 32
	lvirBounds = 0
)

type hdLayout struct {
	Rc   *RECT
	Wpos *windowPos
}

type windowPos struct {
	Hwnd, After  uintptr
	X, Y, Cx, Cy int32
	Flags        uint32
}

type nmHeader struct {
	Hdr    NMHDR
	Item   int32
	Button int32
	Items  uintptr
}

type nmCustomDraw struct {
	Hdr       NMHDR
	DrawStage uint32
	Hdc       uintptr
	Rc        RECT
	ItemSpec  uintptr
	ItemState uint32
	ItemParam uintptr
}

func (a *App) createList() {
	a.list = createWindow(0, "SysListView32", "", WS_CHILD|WS_VISIBLE|WS_TABSTOP|LVS_REPORT|LVS_OWNERDATA|LVS_SHOWSELALWAYS,
		0, 0, 0, 0, a.hwnd, 20)
	send(a.list, LVM_SETEXTENDEDLISTVIEWSTYLE, LVS_EX_FULLROWSELECT|LVS_EX_DOUBLEBUFFER, LVS_EX_FULLROWSELECT|LVS_EX_DOUBLEBUFFER)
	send(a.list, WM_SETFONT, a.f.ui, 0)
	il, _, _ := pImageListCreate.Call(1, uintptr(sc(rowH)), 0x20, 1, 0) // sets the row height
	send(a.list, LVM_SETIMAGELIST, LVSIL_SMALL, il)
	for i := 0; i < numCols; i++ {
		c := LVCOLUMN{Mask: LVCF_FMT | LVCF_WIDTH | LVCF_TEXT, Cx: sc(defaultWidths[i]), Text: u16(colTitles[i])}
		if rightAligned(i) {
			c.Fmt = LVCFMT_RIGHT
		}
		send(a.list, LVM_INSERTCOLUMN, uintptr(i), uintptr(unsafe.Pointer(&c)))
	}
	a.header = send(a.list, LVM_GETHEADER, 0, 0)
	send(a.header, WM_SETFONT, a.f.small, 0)
	pSetWindowSubclass.Call(a.list, a.guardedSub(a.listSubclass), 1, 0)
	pSetWindowSubclass.Call(a.header, a.guardedSub(a.headerSubclass), 4, 0)
}

// headerSubclass makes the header taller than its font asks for
func (a *App) headerSubclass(h, msg, wp, lp, id, ref uintptr) uintptr {
	r, _, _ := pDefSubclassProc.Call(h, msg, wp, lp)
	if msg == 0x1205 { // HDM_LAYOUT
		l := (*hdLayout)(unsafe.Pointer(lp))
		l.Wpos.Cy = sc(headerH)
		l.Rc.Top = l.Wpos.Y + sc(headerH)
	}
	return r
}

// listSubclass catches what the header tells the list: drawing, resizing, right-clicks; and the mouse for hover
func (a *App) listSubclass(h, msg, wp, lp, id, ref uintptr) uintptr {
	switch msg {
	case WM_NOTIFY:
		nm := (*NMHDR)(unsafe.Pointer(lp))
		if nm.HwndFrom == a.header {
			switch nm.Code {
			case NM_CUSTOMDRAW:
				return a.headerDraw((*nmCustomDraw)(unsafe.Pointer(lp)))
			case NM_RCLICK:
				a.headerMenu()
				return 1
			case HDN_ENDTRACK, HDN_DIVIDERDBLCLK:
				post(a.hwnd, msgCols, 0, 0)
			}
		}
	case WM_MOUSEMOVE:
		if row := a.hitRow(int32(int16(lp)), int32(int16(lp>>16))); row != a.hotRow {
			a.redrawRow(a.hotRow)
			a.hotRow = row
			a.redrawRow(row)
			trackLeave(h)
		}
	case WM_MOUSELEAVE:
		a.redrawRow(a.hotRow)
		a.hotRow = -1
	case WM_KEYDOWN:
		if wp == 'A' && keyDown(VK_CONTROL) {
			for _, id := range shownIDs(a.view) {
				a.sel[id] = true
			}
			a.syncSelection()
			return 0
		}
	}
	r, _, _ := pDefSubclassProc.Call(h, msg, wp, lp)
	return r
}

func (a *App) hitRow(x, y int32) int {
	hi := LVHITTESTINFO{Pt: POINT{x, y}}
	r := int32(send(a.list, LVM_SUBITEMHITTEST, 0, uintptr(unsafe.Pointer(&hi))))
	if r < 0 || int(hi.Item) >= len(a.view) {
		return -1
	}
	return int(hi.Item)
}

func (a *App) redrawRow(i int) {
	if i >= 0 && i < len(a.view) {
		send(a.list, LVM_REDRAWITEMS, uintptr(i), uintptr(i))
	}
}

// ---------------- rows shown, selection ----------------

func (a *App) rebuild() {
	if a.snap == nil {
		return
	}
	a.view = buildView(a.snap, a.sort, a.searchText, a.open)
	// rows no longer shown (removed, filtered out) leave the selection
	shown := map[int64]bool{}
	for _, id := range shownIDs(a.view) {
		shown[id] = true
	}
	for id := range a.sel {
		if !shown[id] {
			delete(a.sel, id)
		}
	}
	a.adjusting = true
	send(a.list, LVM_SETITEMCOUNT, uintptr(len(a.view)), 0x2) // LVSICF_NOSCROLL
	a.adjusting = false
	a.syncSelection()
	pInvalidateRect.Call(a.list, 0, 0)
	pInvalidateRect.Call(a.header, 0, 0)
}

// syncSelection sets the list's selected rows from a.sel
func (a *App) syncSelection() {
	a.adjusting = true
	clear := LVITEM{StateMask: LVIS_SELECTED}
	send(a.list, LVM_SETITEMSTATE, ^uintptr(0), uintptr(unsafe.Pointer(&clear)))
	for i, e := range a.view {
		if a.entrySelected(e) {
			on := LVITEM{State: LVIS_SELECTED, StateMask: LVIS_SELECTED}
			send(a.list, LVM_SETITEMSTATE, uintptr(i), uintptr(unsafe.Pointer(&on)))
		}
	}
	a.adjusting = false
	a.paintTools()
}

func (a *App) entrySelected(e *entry) bool {
	if len(e.ids) == 0 {
		return false
	}
	for _, id := range e.ids {
		if !a.sel[id] {
			return false
		}
	}
	return true
}

// onSelection reads the list's selected rows into a.sel (after a click, a key, a marquee)
func (a *App) onSelection() {
	a.selPending = false
	sel := map[int64]bool{}
	for i := -1; ; {
		i = int(int32(send(a.list, LVM_GETNEXTITEM, uintptr(i), LVNI_SELECTED)))
		if i < 0 || i >= len(a.view) {
			break
		}
		for _, id := range a.view[i].ids {
			sel[id] = true
		}
	}
	// an open group's part rows: a part unselected below a selected group header stays unselected
	for i, e := range a.view {
		if !e.isGroup() || !e.open {
			continue
		}
		st := send(a.list, LVM_GETITEMSTATE, uintptr(i), LVIS_SELECTED)
		if st&LVIS_SELECTED == 0 {
			continue
		}
		for _, p := range a.view[i+1:] {
			if !p.part {
				break
			}
			if send(a.list, LVM_GETITEMSTATE, uintptr(indexOf(a.view, p)), LVIS_SELECTED)&LVIS_SELECTED == 0 {
				sel[p.it.ID] = false
				delete(sel, p.it.ID)
			}
		}
	}
	a.sel = sel
	a.paintTools()
}

func indexOf(v []*entry, e *entry) int {
	for i, x := range v {
		if x == e {
			return i
		}
	}
	return -1
}

// selectedIDs: the selected downloads in the order shown
func (a *App) selectedIDs() []int64 {
	var ids []int64
	for _, id := range shownIDs(a.view) {
		if a.sel[id] {
			ids = append(ids, id)
		}
	}
	return ids
}

func (a *App) selectedItems() []manager.ItemView {
	want := map[int64]bool{}
	for _, id := range a.selectedIDs() {
		want[id] = true
	}
	var out []manager.ItemView
	for _, it := range a.snap.Items {
		if want[it.ID] {
			out = append(out, it)
		}
	}
	return out
}

// paintTools redraws the buttons that need a selection, so they show whether they can be used
func (a *App) paintTools() {
	for _, t := range a.tools {
		if t.needsSel {
			pInvalidateRect.Call(t.h, 0, 0)
		}
	}
}

// ---------------- columns ----------------

// applyColumns sets the saved widths when they change (another window, Reset column widths)
func (a *App) applyColumns(cols map[string]int) {
	key := fmt.Sprint(cols)
	if key == a.colsKey {
		return
	}
	a.colsKey = key
	a.fitColumns()
}

// fitColumns: the saved widths, or the default layout with Name taking the room that is left
func (a *App) fitColumns() {
	if a.list == 0 || a.snap == nil {
		return
	}
	cols := a.snap.Columns
	if len(cols) > 0 {
		for i, k := range manager.ColumnKeys {
			send(a.list, LVM_SETCOLUMNWIDTH, uintptr(i), uintptr(sc(cols[k])))
		}
		return
	}
	r := clientRect(a.list)
	used := int32(0)
	for i, w := range defaultWidths {
		if i != colName {
			used += sc(w)
			send(a.list, LVM_SETCOLUMNWIDTH, uintptr(i), uintptr(sc(w)))
		}
	}
	vs, _, _ := pGetSystemMetrics.Call(2) // SM_CXVSCROLL
	send(a.list, LVM_SETCOLUMNWIDTH, colName, uintptr(imax(r.Right-used-int32(vs)-1, sc(200))))
}

// saveColumns keeps the widths after a column is resized
func (a *App) saveColumns() {
	w := map[string]int{}
	for i, k := range manager.ColumnKeys {
		px := int32(send(a.list, LVM_GETCOLUMNWIDTH, uintptr(i), 0))
		w[k] = int(px) * 96 / int(dpi)
	}
	if err := a.mgr.SetColumnWidths(w); err != nil {
		a.toast(err.Error(), "error")
		return
	}
	a.refresh()
}

func (a *App) resetColumns() {
	if !a.ask(a.swOrMain(), askOpts{title: "Reset column widths?", text: "Every column goes back to its starting width.", ok: "Reset widths"}).ok {
		return
	}
	if err := a.mgr.SetColumnWidths(nil); err != nil {
		a.toast(err.Error(), "error")
	}
	a.refresh()
	a.colsKey = "-"
	a.applyColumns(a.snap.Columns)
}

func (a *App) swOrMain() uintptr {
	if a.sw != nil {
		return a.sw.hwnd
	}
	return a.hwnd
}

// ---------------- sorting ----------------

func (a *App) clickHead(col int) {
	if !sortable(col) {
		return
	}
	first := -1 // numbers: largest first
	if textCol(col) || col == colStatus {
		first = 1
	}
	switch {
	case a.sort.col != col:
		a.sort = sortState{col, first}
	case a.sort.dir == first:
		a.sort.dir = -first
	default:
		a.sort = sortState{col: -1}
	}
	a.rebuild()
}

func (a *App) headerMenu() {
	pt := cursorPos()
	hp := pt
	pScreenToClient.Call(a.header, uintptr(unsafe.Pointer(&hp)))
	hi := HDHITTESTINFO{Pt: hp}
	col := int(int32(send(a.header, HDM_HITTEST, 0, uintptr(unsafe.Pointer(&hi)))))
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)
	add := func(id int, label string, flags uintptr) {
		pAppendMenu.Call(m, MF_STRING|flags, uintptr(id), uintptr(unsafe.Pointer(u16(label))))
	}
	if col >= 0 && sortable(col) {
		name := colTitles[col]
		up, down := "A to Z", "Z to A"
		if col == colStatus {
			up, down = "in the Status order", "in reverse Status order"
		} else if !textCol(col) {
			up, down = "smallest first", "largest first"
		}
		check := func(dir int) uintptr {
			if a.sort.col == col && a.sort.dir == dir {
				return MF_CHECKED
			}
			return 0
		}
		add(1, "Sort by "+name+", "+up, check(1))
		add(2, "Sort by "+name+", "+down, check(-1))
		add(8, "Sort queue once by "+name+", "+up, 0)
		add(9, "Sort queue once by "+name+", "+down, 0)
		pAppendMenu.Call(m, MF_SEPARATOR, 0, 0)
	}
	fs := a.snap.ForceSort
	on := func(v string) uintptr {
		if fs == v {
			return MF_CHECKED
		}
		return 0
	}
	add(3, "Force Name Sort A to Z", on("az"))
	add(4, "Force Name Sort Z to A", on("za"))
	if fs != "" {
		add(5, "Stop Force Name Sort", 0)
	}
	if a.sort.col >= 0 {
		add(6, "Back to the queue order", 0)
	}
	pAppendMenu.Call(m, MF_SEPARATOR, 0, 0)
	add(7, "Reset column widths", 0)
	cmd, _, _ := pTrackPopupMenu.Call(m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, a.hwnd, 0)
	switch cmd {
	case 1, 2:
		dir := 1
		if cmd == 2 {
			dir = -1
		}
		a.sort = sortState{col, dir}
		a.rebuild()
	case 8, 9:
		// the queue itself takes this order one time; the table keeps showing what it showed
		before := a.sort
		a.sort = sortState{col, map[uintptr]int{8: 1, 9: -1}[cmd]}
		a.rebuild()
		ids := shownIDs(a.view)
		a.sort = before
		a.mgr.Arrange(ids, false)
		a.refresh()
	case 3, 4, 5:
		s := a.mgr.Settings()
		s.ForceNameSort = map[uintptr]string{3: "az", 4: "za", 5: ""}[cmd]
		if err := a.mgr.SetSettings(s); err != nil {
			a.toast(err.Error(), "error")
		}
		a.refresh()
	case 6:
		a.sort = sortState{col: -1}
		a.rebuild()
	case 7:
		a.resetColumns()
	}
}

// ---------------- notifications from the list ----------------

func (a *App) onNotify(nm *NMHDR, lp uintptr) uintptr {
	if nm.HwndFrom != a.list {
		return 0
	}
	switch nm.Code {
	case NM_CUSTOMDRAW:
		return a.rowDraw((*NMLVCUSTOMDRAW)(unsafe.Pointer(lp)))
	case LVN_ITEMCHANGED, LVN_ODSTATECHANGED:
		if !a.adjusting && !a.selPending {
			a.selPending = true
			post(a.hwnd, msgSel, 0, 0)
		}
	case LVN_COLUMNCLICK:
		a.clickHead(int((*NMLISTVIEW)(unsafe.Pointer(lp)).SubItem))
	case NM_CLICK:
		ia := (*NMITEMACTIVATE)(unsafe.Pointer(lp))
		a.clickCell(int(ia.Item), int(ia.SubItem), ia.Action.X)
	case NM_DBLCLK:
		ia := (*NMITEMACTIVATE)(unsafe.Pointer(lp))
		if i := int(ia.Item); i >= 0 && i < len(a.view) && ia.SubItem != colAct {
			e := a.view[i]
			if e.isGroup() {
				a.toggleGroup(e.group)
			} else {
				a.revealFile(e.it.ID)
			}
		}
	case NM_RCLICK:
		ia := (*NMITEMACTIVATE)(unsafe.Pointer(lp))
		if i := int(ia.Item); i >= 0 && i < len(a.view) {
			if !a.entrySelected(a.view[i]) {
				a.sel = map[int64]bool{}
				for _, id := range a.view[i].ids {
					a.sel[id] = true
				}
				a.syncSelection()
			}
			a.rowMenu()
		}
	case LVN_KEYDOWN:
		switch (*NMLVKEYDOWN)(unsafe.Pointer(lp)).VKey {
		case VK_DELETE:
			if ids := a.selectedIDs(); len(ids) > 0 {
				a.removeRows(ids)
			}
		case VK_ESCAPE:
			a.sel = map[int64]bool{}
			a.syncSelection()
		}
	}
	return 0
}

// clickCell: the check box ticks a row active or inactive, [+] opens a group
func (a *App) clickCell(i, sub int, x int32) {
	if i < 0 || i >= len(a.view) {
		return
	}
	e := a.view[i]
	switch {
	case sub == colAct:
		on := !a.anyActive(e)
		action := "deactivate"
		if on {
			action = "activate"
		}
		a.act(action, e.ids, "")
	case sub == colName && e.isGroup():
		var r RECT
		r.Top, r.Left = colName, lvirBounds
		send(a.list, LVM_GETSUBITEMRECT, uintptr(i), uintptr(unsafe.Pointer(&r)))
		if x < r.Left+sc(30) {
			a.toggleGroup(e.group)
		}
	}
}

func (a *App) anyActive(e *entry) bool {
	if !e.isGroup() {
		return e.it.Active
	}
	for _, it := range a.snap.Items {
		if it.URL == e.group && it.Active {
			return true
		}
	}
	return false
}

func (a *App) allActive(e *entry) bool {
	for _, it := range a.snap.Items {
		if it.URL == e.group && !it.Active {
			return false
		}
	}
	return true
}

func (a *App) toggleGroup(link string) {
	a.open[link] = !a.open[link]
	a.rebuild()
}

func (a *App) expandAll() {
	all := true
	var groups []string
	for _, e := range a.view {
		if e.isGroup() {
			groups = append(groups, e.group)
			all = all && e.open
		}
	}
	for _, g := range groups {
		a.open[g] = !all
	}
	a.rebuild()
}

func (a *App) revealFile(id int64) {
	p, err := a.mgr.FilePath(id)
	if err == nil {
		err = a.o.RevealFile(p)
	}
	if err != nil {
		a.toast(err.Error(), "warn")
	}
}

// moveRows: while a column is sorted the sort decides the order the rows end up in. Top puts the selected rows
// first in the order shown, Bottom puts them last in the opposite order, Up and Down first make the whole list the
// order shown, and afterwards the table shows the queue order again (Top and Bottom keep the sort).
func (a *App) moveRows(action string) {
	ids := a.selectedIDs()
	if a.sort.col < 0 {
		a.act(action, ids, "")
		return
	}
	switch action {
	case "top":
		a.mgr.Arrange(ids, false)
	case "bottom":
		rev := make([]int64, len(ids))
		for i, id := range ids {
			rev[len(ids)-1-i] = id
		}
		a.mgr.Arrange(rev, true)
	default:
		a.mgr.Arrange(shownIDs(a.view), false)
		a.mgr.Move(ids, action)
		a.sort = sortState{col: -1} // a one-step move would not show in a sorted table
	}
	a.refresh()
}

func (a *App) removeRows(ids []int64) {
	r := a.ask(a.hwnd, askOpts{title: "Remove " + plural(len(ids), "row", "rows") + "?",
		text: "The rows leave the list. Downloads that are running are stopped first.",
		ok:   "Remove", danger: true,
		check: "Also delete the downloaded files from disk", checkOK: "Remove and delete files"})
	if !r.ok {
		return
	}
	if r.checked {
		a.act("removefiles", ids, "")
	} else {
		a.act("remove", ids, "")
	}
}

// ---------------- the row menu ----------------

func (a *App) rowMenu() {
	ids := a.selectedIDs()
	if len(ids) == 0 {
		return
	}
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)
	cats, _, _ := pCreatePopupMenu.Call()
	add := func(menu uintptr, id int, label string) {
		pAppendMenu.Call(menu, MF_STRING, uintptr(id), uintptr(unsafe.Pointer(u16(label))))
	}
	sep := func() { pAppendMenu.Call(m, MF_SEPARATOR, 0, 0) }
	add(m, 1, "Start")
	add(m, 2, "Pause")
	add(m, 3, "Force start")
	sep()
	add(m, 4, "Set active")
	add(m, 5, "Set inactive")
	sep()
	add(m, 6, "Move to top")
	add(m, 7, "Move up")
	add(m, 8, "Move down")
	add(m, 9, "Move to bottom")
	sep()
	add(m, 10, "Reset server")
	add(m, 11, "Change server to…")
	sep()
	add(cats, 100, "No category")
	for i, c := range a.snap.Categories {
		add(cats, 101+i, c.Name)
	}
	pAppendMenu.Call(m, MF_POPUP, cats, uintptr(unsafe.Pointer(u16("Set category"))))
	sep()
	add(m, 12, "Get playlist (.m3u8)")
	add(m, 13, "Copy link")
	add(m, 14, "Copy extended link")
	sep()
	add(m, 15, "Show file in folder")
	add(m, 16, "Open Done folder")
	sep()
	add(m, 17, "Remove…")
	pt := cursorPos()
	cmd, _, _ := pTrackPopupMenu.Call(m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, a.hwnd, 0)
	switch {
	case cmd >= 1 && cmd <= 5:
		a.act([]string{"", "start", "pause", "forcestart", "activate", "deactivate"}[cmd], ids, "")
	case cmd >= 6 && cmd <= 9:
		a.moveRows([]string{"top", "up", "down", "bottom"}[cmd-6])
	case cmd == 10:
		a.act("resetserver", ids, "")
	case cmd == 11:
		r := a.ask(a.hwnd, askOpts{title: "Change server", ok: "Change server",
			text:  "Server for the selected rows, like f42. It is kept until Reset server.",
			input: " ", inputHint: "f42"})
		if r.ok && strings.TrimSpace(r.text) != "" {
			a.act("changeserver", ids, strings.TrimSpace(r.text))
		}
	case cmd >= 100 && int(cmd)-101 < len(a.snap.Categories):
		cat := ""
		if cmd > 100 {
			cat = a.snap.Categories[cmd-101].ID
		}
		a.changeCategory(cat)
	case cmd == 12:
		a.act("m3u8", ids, "")
	case cmd == 13:
		var lines []string
		for _, it := range a.selectedItems() {
			lines = append(lines, it.URL)
		}
		a.copyLines(dedupe(lines))
	case cmd == 14:
		a.copyExtended(ids)
	case cmd == 15:
		a.revealFile(ids[0])
	case cmd == 16:
		a.openDone(ids[0])
	case cmd == 17:
		a.removeRows(ids)
	}
}

func dedupe(lines []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range lines {
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}

func (a *App) copyLines(lines []string) {
	if setClipboard(a.hwnd, strings.Join(lines, "\r\n")) {
		a.toast("Copied "+plural(len(lines), "link", "links")+".", "ok")
	} else {
		a.toast("The clipboard is busy. Try again.", "warn")
	}
}

// copyExtended waits up to 8 s for lengths still being looked up, then copies
func (a *App) copyExtended(ids []int64) {
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	pick := func(s manager.Snapshot) (lines []string, coming bool) {
		for _, it := range s.Items {
			if want[it.ID] {
				coming = coming || it.LengthComing
				lines = append(lines, extendedLink(it))
			}
		}
		return dedupe(lines), coming
	}
	if lines, coming := pick(a.mgr.Snapshot()); !coming {
		a.copyLines(lines)
		return
	}
	a.toast("Waiting for the video lengths…", "info")
	go func() {
		defer crash.Recover("copying lines", nil)
		end := time.Now().Add(8 * time.Second)
		for {
			lines, coming := pick(a.mgr.Snapshot())
			if !coming || time.Now().After(end) {
				a.runOnUI(func() { a.copyLines(lines) })
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
	}()
}

func (a *App) changeCategory(catID string) {
	var items []manager.ItemView
	hasFiles := false
	for _, it := range a.selectedItems() {
		if it.Category != catID {
			items = append(items, it)
			hasFiles = hasFiles || it.Bytes > 0 || it.Status == "complete"
		}
	}
	if len(items) == 0 {
		return
	}
	target := "no category"
	for _, c := range a.snap.Categories {
		if c.ID == catID {
			target = "“" + c.Name + "”"
		}
	}
	what := plural(len(items), "row", "rows")
	o := askOpts{title: "Change category to " + target + "?", ok: "Change category",
		text: what + " will be moved to " + target + " and start in its folders. Nothing has been downloaded for them yet, so no files are deleted."}
	if hasFiles {
		o.ok, o.danger = "Delete files and restart", true
		o.text = what + " will be moved to " + target + ". Their files in the old category’s folders (the unfinished video, the finished video and any saved playlist) will be deleted, and each download starts again from the beginning in the new folders. Downloads that are running are stopped first."
	}
	if !a.ask(a.hwnd, o).ok {
		return
	}
	ids := make([]int64, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	a.act("setcategory", ids, catID)
}

// ---------------- drawing ----------------

func (a *App) headerDraw(cd *nmCustomDraw) uintptr {
	switch cd.DrawStage {
	case CDDS_PREPAINT:
		r := clientRect(a.header)
		fill(cd.Hdc, r, pal.bg)
		return CDRF_NOTIFYITEMDRAW | CDRF_NOTIFYPOSTPAINT
	case CDDS_POSTPAINT:
		r := clientRect(a.header)
		fill(cd.Hdc, RECT{r.Left, r.Bottom - 1, r.Right, r.Bottom}, pal.border)
		return 0
	case CDDS_ITEMPREPAINT:
		col := int(cd.ItemSpec)
		r := cd.Rc
		fill(cd.Hdc, r, pal.bg)
		fill(cd.Hdc, RECT{r.Right - 1, r.Top + sc(9), r.Right, r.Bottom - sc(9)}, pal.border)
		fill(cd.Hdc, RECT{r.Left, r.Bottom - 1, r.Right, r.Bottom}, pal.border)
		if col == colAct {
			on, mixed := a.activeState()
			s := sc(16)
			box := RECT{(r.Left + r.Right - s) / 2, (r.Top + r.Bottom - s) / 2, 0, 0}
			box.Right, box.Bottom = box.Left+s, box.Top+s
			drawCheck(cd.Hdc, box, on, mixed, false)
			return CDRF_SKIPDEFAULT
		}
		tc := pal.text2
		title := colTitles[col]
		tr := RECT{r.Left + sc(10), r.Top, r.Right - sc(10), r.Bottom}
		flags := uint32(DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS)
		if rightAligned(col) {
			flags |= DT_RIGHT
		}
		if a.sort.col == col || col == colName && a.snap != nil && a.snap.ForceSort != "" && a.sort.col < 0 {
			tc = pal.text
			arrow := "\uE70E" // up
			if a.sort.col == col && a.sort.dir < 0 || a.sort.col < 0 && a.snap.ForceSort == "za" {
				arrow = "\uE70D"
			}
			ar := RECT{tr.Left, r.Top, tr.Right, r.Bottom}
			if rightAligned(col) {
				drawText(cd.Hdc, arrow, RECT{tr.Left, r.Top, tr.Left + sc(14), r.Bottom}, pal.accent, a.f.iconSmall, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
			} else {
				hdc := cd.Hdc
				w := textWidth(hdc, title, a.f.small)
				ar.Left = imin(tr.Left+w+sc(6), tr.Right-sc(14))
				drawText(cd.Hdc, arrow, ar, pal.accent, a.f.iconSmall, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
				tr.Right = ar.Left - sc(2)
			}
		}
		drawText(cd.Hdc, title, tr, tc, a.f.small, flags)
		return CDRF_SKIPDEFAULT
	}
	return 0
}

// activeState: the header check box, ticked when every row shown is active, a dash when some are
func (a *App) activeState() (all, mixed bool) {
	if a.snap == nil {
		return false, false
	}
	shown := shownIDs(a.view)
	if len(shown) == 0 {
		return false, false
	}
	want := map[int64]bool{}
	for _, id := range shown {
		want[id] = true
	}
	n := 0
	for _, it := range a.snap.Items {
		if want[it.ID] && it.Active {
			n++
		}
	}
	return n == len(shown), n > 0 && n < len(shown)
}

func (a *App) rowDraw(cd *NMLVCUSTOMDRAW) uintptr {
	switch cd.DrawStage {
	case CDDS_PREPAINT:
		return CDRF_NOTIFYITEMDRAW | CDRF_NOTIFYPOSTPAINT
	case CDDS_ITEMPREPAINT:
		i := int(cd.ItemSpec)
		if i < len(a.view) {
			a.drawRow(cd.Hdc, i)
		}
		return CDRF_SKIPDEFAULT
	case CDDS_POSTPAINT:
		a.drawEmpty(cd.Hdc)
	}
	return 0
}

// drawEmpty paints under the last row (the themed list draws column lines there) and says why the list is empty
func (a *App) drawEmpty(hdc uintptr) {
	r := clientRect(a.list)
	hr := windowRect(a.header)
	top := hr.Bottom - hr.Top
	if n := len(a.view); n > 0 {
		var last RECT
		send(a.list, LVM_GETITEMRECT, uintptr(n-1), uintptr(unsafe.Pointer(&last)))
		top = imax(top, last.Bottom)
	}
	if top >= r.Bottom {
		return
	}
	fill(hdc, RECT{0, top, r.Right, r.Bottom}, pal.list)
	if len(a.view) > 0 || a.snap == nil {
		return
	}
	title, sub := "No downloads yet", "Paste links in the box above and press Add to list."
	if a.searchText != "" {
		title, sub = "No names match the search", "Press Esc in the search box to show every row."
	}
	mid := top + (r.Bottom-top)/3
	drawText(hdc, title, RECT{0, mid - sc(28), r.Right, mid}, pal.text, a.f.title, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	drawText(hdc, sub, RECT{0, mid + sc(6), r.Right, mid + sc(30)}, pal.text2, a.f.ui, DT_CENTER|DT_SINGLELINE)
}

func (a *App) drawRow(hdc uintptr, i int) {
	e := a.view[i]
	var row RECT
	row.Left = lvirBounds
	send(a.list, LVM_GETITEMRECT, uintptr(i), uintptr(unsafe.Pointer(&row)))
	full := clientRect(a.list)
	row.Right = imax(row.Right, full.Right)
	selected := a.entrySelected(e)
	bg := pal.list
	switch {
	case selected:
		bg = pal.raised
	case i == a.hotRow:
		bg = pal.hover
	case e.part:
		bg = pal.bg
	}
	fill(hdc, row, bg)
	fill(hdc, RECT{row.Left, row.Bottom - 1, row.Right, row.Bottom}, pal.border)
	if selected {
		fill(hdc, RECT{0, row.Top, sc(3), row.Bottom - 1}, pal.accent) // the selection spine
	}
	it := e.it
	st := statusOf(it)
	if e.isGroup() {
		st = statusOf(e.lead)
		if e.it.Status == "complete" {
			st = status{label: "Finished", kind: "complete"}
		} else if e.it.Status == "downloading" {
			st = status{label: "Downloading", kind: "downloading"}
		}
		st.detail = fmt.Sprintf("%d/%d Finished", e.done, e.parts)
		st.pill = ""
	}
	muted := !e.isGroup() && !it.Active || e.isGroup() && !a.anyActive(e)
	textC := pal.text
	if muted {
		textC = pal.muted
	}
	x := row.Left
	for col := 0; col < numCols; col++ {
		w := int32(send(a.list, LVM_GETCOLUMNWIDTH, uintptr(col), 0))
		cell := RECT{x, row.Top, x + w, row.Bottom - 1}
		x += w
		if cell.Right < 0 || cell.Left > full.Right {
			continue
		}
		in := RECT{cell.Left + sc(10), cell.Top, cell.Right - sc(10), cell.Bottom}
		right := uint32(DT_RIGHT | DT_VCENTER | DT_SINGLELINE)
		left := uint32(DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS)
		switch col {
		case colAct:
			s := sc(16)
			box := RECT{(cell.Left + cell.Right - s) / 2, (cell.Top + cell.Bottom - s) / 2, 0, 0}
			box.Right, box.Bottom = box.Left+s, box.Top+s
			on, mixed := it.Active, false
			if e.isGroup() {
				on = a.allActive(e)
				mixed = !on && a.anyActive(e)
			}
			drawCheck(hdc, box, on, mixed, i == a.hotRow)
		case colNum:
			if !e.part {
				drawText(hdc, fmt.Sprint(e.q+1), in, pal.muted, a.f.num, right)
			}
		case colName:
			nr := in
			if e.part {
				nr.Left += sc(22)
			}
			if e.isGroup() {
				g := icoAdd
				if e.open {
					g = icoMinus
				}
				drawText(hdc, g, RECT{nr.Left, nr.Top, nr.Left + sc(16), nr.Bottom}, pal.text2, a.f.iconSmall, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
				nr.Left += sc(22)
			}
			name := orStr(it.Name, it.URL)
			if e.isGroup() {
				name += fmt.Sprintf("  (%d parts)", e.parts)
			}
			drawText(hdc, name, nr, textC, a.f.ui, left)
		case colStatus:
			sr := in
			if it.Forced && !e.isGroup() {
				drawText(hdc, icoBolt, RECT{sr.Left, sr.Top, sr.Left + sc(14), sr.Bottom}, pal.accent, a.f.iconSmall, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
				sr.Left += sc(18)
			}
			c := statusColor(st.kind)
			if muted && st.kind != "error" {
				c = pal.muted
			}
			lw := imin(textWidth(hdc, st.label, a.f.ui), sr.Right-sr.Left)
			drawText(hdc, st.label, sr, c, a.f.ui, left)
			sr.Left += lw + sc(8)
			if st.pill != "" && sr.Right-sr.Left > sc(30) {
				pw := textWidth(hdc, st.pill, a.f.small) + sc(12)
				pr := RECT{sr.Left, (sr.Top+sr.Bottom)/2 - sc(9), sr.Left + pw, (sr.Top+sr.Bottom)/2 + sc(9)}
				roundRect(hdc, pr, pal.pressed, pal.pressed, 9)
				drawText(hdc, st.pill, pr, pal.text, a.f.small, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
				sr.Left = pr.Right + sc(8)
			}
			if st.detail != "" && sr.Right-sr.Left > sc(20) {
				drawText(hdc, st.detail, sr, pal.muted, a.f.small, left)
			}
		case colProgress:
			pct := it.Percent
			if it.Status == "complete" {
				pct = 100
			}
			if pct <= 0 && it.Status != "downloading" {
				continue
			}
			label := fmt.Sprintf("%.0f%%", pct)
			lw := sc(36)
			bar := RECT{in.Left, (in.Top+in.Bottom)/2 - sc(3), in.Right - lw - sc(6), (in.Top+in.Bottom)/2 + sc(3)}
			if bar.Right-bar.Left > sc(12) {
				roundRect(hdc, bar, pal.pressed, pal.pressed, 3)
				fc := pal.accent
				switch {
				case it.Status == "complete":
					fc = pal.ok
				case it.Status == "error":
					fc = pal.err
				case it.Status != "downloading":
					fc = pal.muted
				}
				done := bar
				done.Right = bar.Left + int32(float64(bar.Right-bar.Left)*min64(pct, 100)/100)
				if done.Right-done.Left >= sc(6) {
					roundRect(hdc, done, fc, fc, 3)
				}
			}
			drawText(hdc, label, RECT{in.Right - lw, in.Top, in.Right, in.Bottom}, pal.text2, a.f.num, right)
		case colSpeed:
			if it.Status == "downloading" {
				drawText(hdc, fmtSpeed(it.Speed), in, textC, a.f.num, right)
			}
		case colEta:
			if it.Status == "downloading" {
				drawText(hdc, fmtEta(it.EtaSec), in, pal.text2, a.f.num, right)
			}
		case colSize:
			drawText(hdc, fmtBytes(it.Bytes), in, pal.text2, a.f.num, right)
		case colFull:
			if it.FullSize > 0 {
				s := fmtBytes(it.FullSize)
				if it.Status != "complete" {
					s = "~" + s
				}
				drawText(hdc, s, in, pal.text2, a.f.num, right)
			}
		case colServer:
			if it.Server == "" {
				continue
			}
			idx, ok := a.serverIndex[it.Server]
			if !ok {
				idx = len(a.serverIndex)
				a.serverIndex[it.Server] = idx
			}
			cy := float32(in.Top+in.Bottom) / 2
			fillCircle(hdc, float32(in.Left+sc(4)), cy, float32(sc(4)), serverColor(idx))
			drawText(hdc, it.Server, RECT{in.Left + sc(14), in.Top, in.Right, in.Bottom}, textC, a.f.num, left)
		case colExpires:
			s, c := fmtExpires(it.Expires, time.Now()), pal.text2
			if strings.HasPrefix(s, "Expired") {
				c = pal.err
			}
			drawText(hdc, s, in, c, a.f.num, right)
		case colCategory:
			drawText(hdc, it.CategoryName, in, pal.text2, a.f.ui, left)
		case colStart:
			drawText(hdc, fmtClock(it.StartSec), in, pal.text2, a.f.num, right)
		case colEnd:
			drawText(hdc, fmtClock(it.EndSec), in, pal.text2, a.f.num, right)
		case colDuration:
			drawText(hdc, fmtClock(it.DurSec), in, pal.text2, a.f.num, right)
		}
	}
}

func min64(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
