//go:build windows

package ui

// The Settings window: pages listed on the left, the chosen page on the right (it scrolls when it is taller than the
// window), Save at the bottom. The theme is saved at once; everything else waits for Save.

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unsafe"

	"Recurbate/crash"
	"Recurbate/manager"
)

const (
	pageConnection = iota
	pageFolders
	pageListener
	pageTable
	pageCategories
	pageDownloads
	pageExperimental
	pageWindow
	pageData
	numPages
)

var pageNames = [numPages]string{"Connection", "Folders", "Link listener", "Table", "Categories", "Downloads", "Experimental", "Window", "Program data"}

const panelClass = "RecurbateCCPanel"

var (
	pSetScrollInfo  = user32.NewProc("SetScrollInfo")
	panelRegistered bool
)

type scrollInfo struct {
	Size, Mask    uint32
	Min, Max      int32
	Page          uint32
	Pos, TrackPos int32
}

// item kinds on a page
const (
	itHeading = iota
	itText    // a label over a control
	itHelp    // muted text that wraps
	itCtrl
)

type sItem struct {
	page   int
	kind   int
	text   string
	h      uintptr
	height int  // a control's height at 96 DPI (0 = worked out)
	width  int  // 0 = the whole line, -1 = the line less the controls after it on that line
	row    bool // on the line of the item before
	frame  bool // an edit: drawn inside a rounded box
	x, y   int32
	w, hh  int32
}

type settingsWin struct {
	a                 *App
	hwnd, panel       uintptr
	nav               [numPages]uintptr
	btnSave, btnClose uintptr
	page              int
	items             []*sItem
	scroll, contentH  int32
	orig, cur         manager.Settings
	filling           bool
	note              string
	noteErr           bool
	cookieShown       bool
	order             []string
	cats              []manager.Category
	catSel            int
	redirect          string
	edits             map[string]uintptr
	checks            map[string]*bool
	lbOrder, lbCats   uintptr
	btnRedirect       uintptr
	testOut           *sItem
	themeBtns         [3]uintptr
	browse, open      map[uintptr]string // button -> the edit key it fills / the folder it opens
	actions           map[uintptr]func()
}

func (a *App) openSettings(page int) {
	if a.sw != nil {
		if page >= 0 {
			a.sw.showPage(page)
		}
		show(a.sw.hwnd, SW_SHOW)
		if r, _, _ := pIsIconic.Call(a.sw.hwnd); r != 0 {
			show(a.sw.hwnd, SW_RESTORE)
		}
		pSetForeground.Call(a.sw.hwnd)
		return
	}
	if !panelRegistered {
		cursor, _, _ := pLoadCursor.Call(0, 32512)
		wc := WNDCLASSEX{WndProc: a.guarded(a.panelProc), Instance: hInstance, Cursor: cursor, ClassName: u16(panelClass)}
		wc.Size = uint32(unsafe.Sizeof(wc))
		pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
		panelRegistered = true
	}
	if page < 0 {
		page = pageConnection
	}
	sw := &settingsWin{a: a, page: page, edits: map[string]uintptr{}, checks: map[string]*bool{},
		browse: map[uintptr]string{}, open: map[uintptr]string{}, actions: map[uintptr]func(){}}
	a.sw = sw
	mr := windowRect(a.hwnd)
	w, h := sc(900), sc(680)
	sw.hwnd = createWindow(0, settingsClass, "Settings", WS_OVERLAPPEDWINDOW|WS_CLIPCHILDREN,
		(mr.Left+mr.Right-w)/2, (mr.Top+mr.Bottom-h)/2, w, h, a.hwnd, 0)
	// WS_EX_CONTROLPARENT | WS_EX_COMPOSITED: the page and its controls are drawn off-screen and shown at once, so a
	// page switch never shows the new text over the old controls
	sw.panel = createWindow(0x10000|0x02000000, panelClass, "", WS_CHILD|WS_VISIBLE|WS_VSCROLL|WS_CLIPCHILDREN, 0, 0, 0, 0, sw.hwnd, 0)
	for i, n := range pageNames {
		p := i
		sw.nav[i] = a.addButton(sw.hwnd, uintptr(200+i), n, &button{kind: kindNav, on: func() bool { return sw.page == p }})
	}
	sw.btnClose = a.addButton(sw.hwnd, 230, "Close", &button{kind: kindButton})
	sw.btnSave = a.addButton(sw.hwnd, 231, "Save settings", &button{kind: kindPrimary})
	sw.build()
	sw.load(a.mgr.Settings())
	sw.theme()
	sw.layout()
	sw.showPage(page)
	showPainted(sw.hwnd, SW_SHOWNORMAL)
}

func (sw *settingsWin) theme() {
	themeFrame(sw.hwnd)
	themeControl(sw.panel, "Explorer")
	for _, h := range sw.edits {
		themeControl(h, "Explorer")
	}
	themeControl(sw.lbOrder, "Explorer")
	themeControl(sw.lbCats, "Explorer")
}

// ---------------- building the pages ----------------

func (sw *settingsWin) add(page, kind int, text string) *sItem {
	it := &sItem{page: page, kind: kind, text: text}
	sw.items = append(sw.items, it)
	return it
}

func (sw *settingsWin) heading(p int, s string) { sw.add(p, itHeading, s) }
func (sw *settingsWin) label(p int, s string)   { sw.add(p, itText, s) }
func (sw *settingsWin) help(p int, s string) *sItem {
	return sw.add(p, itHelp, s)
}

func (sw *settingsWin) ctrl(p int, h uintptr, height, width int, row bool) *sItem {
	it := sw.add(p, itCtrl, "")
	it.h, it.height, it.width, it.row = h, height, width, row
	return it
}

// edit adds a text box; lines > 1 makes it a multi-line box that tall
func (sw *settingsWin) edit(p int, key, hint string, lines int, style uint32, width int, row bool) uintptr {
	st := uint32(WS_CHILD|WS_TABSTOP|ES_AUTOHSCROLL) | style
	height := 34
	if lines > 1 {
		st = WS_CHILD | WS_TABSTOP | WS_VSCROLL | ES_MULTILINE | ES_AUTOVSCROLL | ES_WANTRETURN | style
		height = 16 + 20*lines
	}
	h := createWindow(0, "EDIT", "", st, 0, 0, 0, 0, sw.panel, 0)
	send(h, WM_SETFONT, sw.a.f.ui, 0)
	send(h, EM_SETLIMITTEXT, 0, 0)
	if hint != "" {
		send(h, EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(u16(hint))))
	}
	sw.edits[key] = h
	it := sw.ctrl(p, h, height, width, row)
	it.frame = true
	return h
}

func (sw *settingsWin) check(p int, key, label string, v *bool, dim func() bool) uintptr {
	h := sw.a.addButton(sw.panel, 0, label, &button{kind: kindCheck, on: func() bool { return *v }, dim: dim})
	sw.checks[key] = v
	sw.ctrl(p, h, 0, 0, false)
	sw.actions[h] = func() {
		if dim != nil && dim() {
			return
		}
		*v = !*v
		pInvalidateRect.Call(sw.panel, 0, 0)
		sw.changed()
	}
	return h
}

func (sw *settingsWin) btn(p int, label string, width int, row bool, do func()) uintptr {
	h := sw.a.addButton(sw.panel, 0, label, &button{kind: kindButton})
	sw.ctrl(p, h, 34, width, row)
	sw.actions[h] = do
	return h
}

// folder adds a folder box with Browse (and Open when which is not "")
func (sw *settingsWin) folder(p int, key, hint, which string) {
	sw.edit(p, key, hint, 1, 0, -1, false)
	b := sw.btn(p, "Browse…", 96, true, nil)
	sw.browse[b] = key
	if which != "" {
		o := sw.btn(p, "Open", 80, true, nil)
		sw.open[o] = which
	}
}

func (sw *settingsWin) build() {
	a := sw.a
	c := &sw.cur
	p := pageConnection
	sw.heading(p, "Connection")
	sw.label(p, "User-Agent")
	sw.edit(p, "ua", "", 1, 0, 0, false)
	sw.label(p, "Cookie")
	sw.edit(p, "cookie", "", 1, ES_PASSWORD, 0, false)
	send(sw.edits["cookie"], EM_SETPASSWORD, '•', 0)
	sw.btn(p, "Show cookie", 130, false, func() {
		sw.cookieShown = !sw.cookieShown
		ch, label := uintptr('•'), "Show cookie"
		if sw.cookieShown {
			ch, label = 0, "Hide cookie"
		}
		send(sw.edits["cookie"], EM_SETPASSWORD, ch, 0)
		for h, b := range a.buttons {
			if sw.actions[h] != nil && (b.label == "Show cookie" || b.label == "Hide cookie") {
				b.label = label
				pInvalidateRect.Call(h, 0, 0)
			}
		}
		pInvalidateRect.Call(sw.edits["cookie"], 0, 1)
	})
	sw.btn(p, "Replace cookie", 140, true, func() {
		a.replaceCookieFromClipboard(sw.hwnd, sw.takeCookie)
	})
	sw.help(p, "Copy both values from your browser: open the site while signed in, press F12, choose Network, select a request to the site and look under Request headers. They are saved on this computer. Replace cookie uses the text you last copied.")
	sw.label(p, "Cookie keywords (one per line)")
	sw.edit(p, "cookieKeys", "cf_clearance=", 3, 0, 0, false)
	sw.help(p, "While Auto Import Cookies from Clipboard is on (the cookie button next to Settings), anything you copy that starts with one of these becomes the cookie at once. Left blank, cf_clearance= is used.")

	p = pageFolders
	sw.heading(p, "Folders")
	sw.label(p, "Folder button opens")
	sw.btnRedirect = a.addButton(sw.panel, 0, "Normal folders", &button{kind: kindDrop})
	sw.ctrl(p, sw.btnRedirect, 34, 280, false)
	sw.actions[sw.btnRedirect] = sw.redirectMenu
	sw.help(p, "The folder button in the toolbar opens the Finished folder of this category.")
	sw.label(p, "Finished videos")
	sw.folder(p, "done", "Default: next to Recu.exe", "done")
	sw.label(p, "Unfinished videos")
	sw.folder(p, "incomplete", "Default: next to Recu.exe", "incomplete")
	sw.label(p, "Playlists (.m3u8)")
	sw.folder(p, "m3u8", "Default: next to Recu.exe", "m3u8")
	sw.help(p, "Used by downloads without a category, and by categories that leave a folder blank. Leave a box blank to use the folder Recu.exe is in. A video moves from the unfinished to the finished folder when it completes.")

	p = pageListener
	sw.heading(p, "Link listener")
	sw.help(p, "While on, links you copy (from Recu.me, or that match the patterns below) are added to the link box, and saved to the archive file when that is on.")
	sw.check(p, "listen", "Listen to the clipboard and add links to the link box", &c.Listen.Enabled, nil)
	archive := new(bool)
	sw.check(p, "archive", "Archive: save the links to a text file", archive, nil)
	sw.label(p, "Text file")
	sw.edit(p, "listenFile", `Full path, e.g. D:\Links\links.txt`, 1, 0, 0, false)
	sw.help(p, "A .txt file (also .text, .list, .lst, .md or .csv). It is made if it is not there yet, but its folder must exist. New links go above the old ones.")
	backups := new(bool)
	sw.check(p, "backups", "Backups: keep a copy of the archive for each day and a log of every link added, in <file name>.backups next to the file", backups,
		func() bool { return !*archive })
	sw.label(p, "What counts as a link (one regular expression per line)")
	sw.edit(p, "patterns", "", 5, 0, 0, false)
	sw.help(p, "If a pattern has a group in brackets, only what the first group matches is added. Blank lines and lines starting with # are skipped; with nothing here the default finds links like https://Recu.me/video/1234567/play.")
	sw.check(p, "skip", "Skip links that are already in the file", &c.Listen.SkipDuplicates, nil)
	sw.check(p, "private", "Also read copies from private windows (browsers and password managers mark these private)", &c.Listen.AllowPrivate, nil)
	sw.label(p, "Try the patterns")
	sw.edit(p, "test", "Paste some text to see which links the patterns pick out", 3, 0, 0, false)
	sw.btn(p, "Test patterns", 130, false, sw.testPatterns)
	sw.testOut = sw.help(p, "")
	sw.checks["archive"], sw.checks["backups"] = archive, backups

	p = pageTable
	sw.heading(p, "Table")
	sw.label(p, "Status sort order")
	sw.lbOrder = sw.listbox(p, 7*30+4, 280)
	sw.btn(p, "Move up", 110, true, func() { sw.moveOrder(-1) })
	sw.btn(p, "Move down", 110, true, func() { sw.moveOrder(1) })
	sw.help(p, "Sorting by the Status column puts the rows in this order, top first.")
	sw.check(p, "groupSplit", "Group Split Videos", &c.GroupSplit, nil)
	sw.help(p, "Shows the parts of a split video (name, name_01, name_02, ...) as one row. Press + next to the name, or double-click the row, to see the parts.")
	sw.btn(p, "Reset column widths", 180, false, a.resetColumns)
	sw.help(p, "Drag the border on the right of a column heading to resize it. The widths are remembered.")

	p = pageCategories
	sw.heading(p, "Categories")
	sw.help(p, "Each category has its own folders. A folder left blank uses the normal one. Changing the category of a row deletes its files from the old folders and starts it again; removing a category only takes it off its rows.")
	sw.lbCats = sw.listbox(p, 5*30+4, 280)
	sw.btn(p, "Add category", 130, true, func() {
		sw.cats = append(sw.cats, manager.Category{Name: fmt.Sprintf("Category %d", len(sw.cats)+1)})
		sw.catSel = len(sw.cats) - 1
		sw.fillCats()
		sw.changed()
		pSetFocus.Call(sw.edits["catName"])
		send(sw.edits["catName"], EM_SETSEL, 0, ^uintptr(0))
	})
	sw.btn(p, "Remove", 100, true, func() {
		if sw.catSel < 0 || sw.catSel >= len(sw.cats) {
			return
		}
		sw.cats = append(sw.cats[:sw.catSel], sw.cats[sw.catSel+1:]...)
		if sw.catSel > len(sw.cats)-1 {
			sw.catSel = len(sw.cats) - 1
		}
		sw.fillCats()
		sw.changed()
	})
	sw.label(p, "Name")
	sw.edit(p, "catName", "", 1, 0, 0, false)
	sw.label(p, "Finished videos")
	sw.folder(p, "catDone", "Blank: the normal folder", "")
	sw.label(p, "Unfinished videos")
	sw.folder(p, "catIncomplete", "Blank: the normal folder", "")
	sw.label(p, "Playlists (.m3u8)")
	sw.folder(p, "catM3U8", "Blank: the normal folder", "")

	p = pageDownloads
	sw.heading(p, "Downloads")
	sw.help(p, "Normal downloads every active row at the same time. Hybrid downloads one row per server, different servers at the same time. Series downloads one row at a time, top to bottom. Switch modes with the buttons above the list; downloads already running keep going.")
	sw.label(p, "Most downloads at once in Normal mode (0 = no limit)")
	sw.edit(p, "parallel", "", 1, ES_NUMBER, 120, false)
	sw.label(p, "Highest video quality, height in pixels (0 = the best there is)")
	sw.edit(p, "res", "e.g. 720", 1, ES_NUMBER, 120, false)
	sw.check(p, "firstPieces", "Preload Files: new rows download their first two pieces to make their file in the Unfinished folder", &c.FirstPieces, nil)
	sw.check(p, "autoStart", "Start new rows as soon as they are added", &c.AutoStart, nil)

	p = pageExperimental
	sw.heading(p, "Experimental")
	sw.check(p, "unique", "Unique Servers", &c.UniqueServers, nil)
	sw.help(p, "A row that gets a new playlist on the same server as the row above asks the site again, up to Tries times, before it starts. The toolbar's Unique servers button checks the whole list whether this is ticked or not.")
	sw.check(p, "swap", "Change Server Number", &c.UniqueSwap, nil)
	sw.help(p, "Unique Servers gives a repeating row another server by changing the number in its server name (nearest first: f44 → f43, f45, f42, f46 …; with Use Server List ticked, the servers on the Server List first) instead of asking the site again. Time Between Tries is not used then.")
	sw.check(p, "useList", "Use Server List", &c.UseServerList, nil)
	sw.help(p, "Ticked: Change Server Number tries the servers known to work for the link first, then the Server List, then the rest. Unticked: no hints, a row takes any server it can get, nearest first (a wide sweep). Either way, new servers are added to the list.")
	sw.label(p, "Server List")
	sw.edit(p, "serverList", "f41, f42, f43, f44, f45", 3, 0, 0, false)
	sw.help(p, "Every server that hands out a video is added to the end by itself, and nothing is taken off it by itself. Edit it here to remove or add servers; a range such as f01-f99 adds every number in it.")
	sw.label(p, "Non-Working Servers")
	sw.edit(p, "badServers", "f46, f47", 2, 0, 0, false)
	sw.help(p, "Servers that never work (a range such as f01-f05 works too): Change Server Number never tries them. A server that answers one link with an error is only skipped for that link, by itself.")
	sw.label(p, "N Rows Unique (1 to 50)")
	sw.edit(p, "groupRows", "", 1, ES_NUMBER, 120, false)
	sw.help(p, "With Group Split Videos on, a part must not be on the server of any of this many parts above it in its group.")
	sw.label(p, "Tries (1 to 50)")
	sw.edit(p, "tries", "", 1, ES_NUMBER, 120, false)
	sw.help(p, "How many times a row on a repeating server asks again for another one before it keeps what it has: page reads, or with Change Server Number, other server numbers.")
	sw.label(p, "Server Checks at Once (1 to 10)")
	sw.edit(p, "checks", "", 1, ES_NUMBER, 120, false)
	sw.help(p, "How many rows read their playlist at the same time. 1 reads them one after another, like the original program; more is faster but asks the site more at once.")
	sw.label(p, "Time Between Tries, seconds (0.1 to 60)")
	sw.edit(p, "wait", "", 1, 0, 120, false)
	sw.label(p, "FFmpeg location")
	sw.folder(p, "ffmpeg", "Default: ffmpeg in PATH", "")
	sw.help(p, "The folder that ffmpeg.exe and ffprobe.exe are in.")
	sw.check(p, "convert", "Convert to MP4", &c.ConvertMP4, nil)
	sw.check(p, "deleteAfter", "Delete the .ts after conversion", &c.DeleteAfterConvert, func() bool { return !c.ConvertMP4 })

	p = pageWindow
	sw.heading(p, "Window")
	sw.check(p, "minTray", "Minimize to tray", &c.MinimizeToTray, nil)
	sw.check(p, "closeTray", "Close to tray", &c.CloseToTray, nil)
	sw.help(p, "The tray icon brings the window back with a click; right-click it for Show and Exit. Ctrl+Q always shuts Recurbate down.")
	sw.label(p, "Theme (saved at once)")
	for i, t := range []struct{ v, label string }{{"system", "Match Windows"}, {"light", "Light"}, {"dark", "Dark"}} {
		v := t.v
		sw.themeBtns[i] = a.addButton(sw.panel, 0, t.label, &button{kind: kindSegment, seg: i, on: func() bool { return a.themeName == v }})
		sw.ctrl(p, sw.themeBtns[i], 34, 130, i > 0)
		sw.actions[sw.themeBtns[i]] = func() { sw.setTheme(v) }
	}

	p = pageData
	sw.heading(p, "Program data folder")
	sw.folder(p, "dataDir", "Blank: Recu-Settings next to Recu.exe", "data")
	sw.help(p, "One folder for everything Recurbate keeps for itself: settings.json (it holds your cookie), queue.json and Recurbate.log. When you save a new folder they move there at once. A folder that already holds a settings.json or queue.json is refused so nothing is overwritten.")

	for _, h := range sw.edits {
		themeControl(h, "Explorer")
	}
}

func (sw *settingsWin) listbox(p, height, width int) uintptr {
	h := createWindow(0, "LISTBOX", "", WS_CHILD|WS_TABSTOP|WS_VSCROLL|LBS_NOTIFY|LBS_OWNERDRAWFIXED|LBS_NOINTEGRALHEIGHT, 0, 0, 0, 0, sw.panel, 0)
	send(h, WM_SETFONT, sw.a.f.ui, 0)
	sw.ctrl(p, h, height, width, false)
	return h
}

// ---------------- values in and out ----------------

func (sw *settingsWin) load(s manager.Settings) {
	sw.orig, sw.cur = s, s
	sw.filling = true
	defer func() { sw.filling = false }()
	c := &sw.cur
	set := func(k, v string) { setText(sw.edits[k], strings.ReplaceAll(v, "\n", "\r\n")) }
	set("ua", c.UserAgent)
	set("cookie", c.Cookie)
	set("done", c.DoneDir)
	set("incomplete", c.IncompleteDir)
	set("m3u8", c.M3U8Dir)
	set("listenFile", c.Listen.File)
	set("patterns", strings.Join(c.Listen.Patterns, "\n"))
	set("parallel", strconv.Itoa(c.MaxParallel))
	set("res", strconv.Itoa(c.MaxResolution))
	set("groupRows", strconv.Itoa(c.UniqueGroupRows))
	set("tries", strconv.Itoa(c.UniqueTries))
	set("checks", strconv.Itoa(c.ServerChecks))
	set("serverList", strings.Join(c.ServerList, ", "))
	set("badServers", strings.Join(c.BadServers, ", "))
	set("cookieKeys", strings.Join(c.CookieKeys, "\n"))
	set("wait", strconv.FormatFloat(c.UniqueWait, 'f', -1, 64))
	set("ffmpeg", c.FFmpegDir)
	set("dataDir", c.DataDir)
	*sw.checks["archive"] = !c.Listen.NoArchive
	*sw.checks["backups"] = !c.Listen.NoBackups
	sw.order = append([]string(nil), c.StatusOrder...)
	if len(sw.order) == 0 {
		sw.order = append([]string(nil), defaultStatusOrder...)
	}
	sw.fillOrder(0)
	sw.cats = append([]manager.Category(nil), c.Categories...)
	sw.catSel = 0
	sw.redirect = c.FolderRedirect
	sw.fillCats()
	sw.note = ""
	pInvalidateRect.Call(sw.panel, 0, 0)
	pInvalidateRect.Call(sw.hwnd, 0, 0)
}

// collect reads the page into cur; the error names a box that does not hold a number
func (sw *settingsWin) collect() error {
	c := &sw.cur
	get := func(k string) string { return strings.ReplaceAll(getText(sw.edits[k]), "\r\n", "\n") }
	c.UserAgent = strings.TrimSpace(get("ua"))
	c.Cookie = strings.TrimSpace(get("cookie"))
	c.DoneDir, c.IncompleteDir, c.M3U8Dir = strings.TrimSpace(get("done")), strings.TrimSpace(get("incomplete")), strings.TrimSpace(get("m3u8"))
	c.Listen.File = strings.TrimSpace(get("listenFile"))
	c.Listen.Patterns = nil
	for _, l := range strings.Split(get("patterns"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			c.Listen.Patterns = append(c.Listen.Patterns, l)
		}
	}
	if c.Listen.Patterns == nil && sw.orig.Listen.Patterns != nil {
		c.Listen.Patterns = []string{}
	}
	c.Listen.NoArchive = !*sw.checks["archive"]
	c.Listen.NoBackups = !*sw.checks["backups"]
	c.FFmpegDir = strings.TrimSpace(get("ffmpeg"))
	c.ServerList = sameEmpty(strings.FieldsFunc(get("serverList"), isListSep), sw.orig.ServerList)
	c.BadServers = sameEmpty(strings.FieldsFunc(get("badServers"), isListSep), sw.orig.BadServers)
	c.CookieKeys = sameEmpty(strings.Fields(get("cookieKeys")), sw.orig.CookieKeys) // a keyword holds no spaces
	c.DataDir = strings.TrimSpace(get("dataDir"))
	c.StatusOrder = append([]string(nil), sw.order...)
	c.Categories = append([]manager.Category(nil), sw.cats...)
	if len(c.Categories) == 0 && sw.orig.Categories != nil {
		c.Categories = []manager.Category{}
	}
	c.FolderRedirect = sw.redirect
	c.Theme = sw.a.themeName
	var bad []string
	num := func(k, name string, lo, hi int, dst *int) {
		n, err := strconv.Atoi(strings.TrimSpace(get(k)))
		if err != nil || n < lo || hi > 0 && n > hi {
			bad = append(bad, name)
			return
		}
		*dst = n
	}
	num("parallel", "Most downloads at once", 0, 0, &c.MaxParallel)
	num("res", "Highest video quality", 0, 0, &c.MaxResolution)
	num("groupRows", "N Rows Unique (1 to 50)", 1, 50, &c.UniqueGroupRows)
	num("tries", "Tries (1 to 50)", 1, 50, &c.UniqueTries)
	num("checks", "Server Checks at Once (1 to 10)", 1, 10, &c.ServerChecks)
	if f, err := strconv.ParseFloat(strings.TrimSpace(strings.ReplaceAll(get("wait"), ",", ".")), 64); err != nil || f < 0.1 || f > 60 {
		bad = append(bad, "Time Between Tries (0.1 to 60)")
	} else {
		c.UniqueWait = f
	}
	if len(bad) > 0 {
		return fmt.Errorf("Check %s.", strings.Join(bad, ", "))
	}
	return nil
}

// takeCookie shows the cookie saved meanwhile (Replace cookie, Auto Import), so Save does not put the old one back
func (sw *settingsWin) takeCookie() {
	s := sw.a.mgr.Settings()
	sw.orig.Cookie, sw.cur.Cookie = s.Cookie, s.Cookie
	sw.filling = true
	setText(sw.edits["cookie"], s.Cookie)
	sw.filling = false
	sw.changed()
}

// syncServerList puts servers found while the page is open at the end of the Server List box, after whatever was
// typed there, so Save never drops them
func (sw *settingsWin) syncServerList(list []string) {
	have := map[string]bool{}
	for _, s := range sw.orig.ServerList {
		have[s] = true
	}
	var add []string
	for _, s := range list {
		if !have[s] {
			add = append(add, s)
		}
	}
	if len(add) == 0 {
		return
	}
	box := strings.TrimRightFunc(getText(sw.edits["serverList"]), func(r rune) bool { return isListSep(r) })
	if box != "" {
		box += ", "
	}
	sw.filling = true
	setText(sw.edits["serverList"], box+strings.Join(add, ", "))
	sw.filling = false
	sw.orig.ServerList = append([]string(nil), list...)
	sw.changed()
}

// isListSep splits a server box: commas, spaces and new lines
func isListSep(r rune) bool { return r == ',' || unicode.IsSpace(r) }

// sameEmpty: an empty box reads as the stored value's kind of empty, so it does not count as a change
func sameEmpty(v, orig []string) []string {
	if len(v) > 0 {
		return v
	}
	if orig == nil {
		return nil
	}
	return []string{}
}

func (sw *settingsWin) dirty() bool {
	err := sw.collect()
	return err != nil || !reflect.DeepEqual(sw.cur, sw.orig)
}

func (sw *settingsWin) changed() {
	if sw.filling {
		return
	}
	sw.note, sw.noteErr = "", false
	if sw.dirty() {
		sw.note = "You have unsaved changes."
	}
	sw.paintFoot()
}

func (sw *settingsWin) save() {
	if err := sw.collect(); err != nil {
		sw.note, sw.noteErr = err.Error(), true
		sw.paintFoot()
		return
	}
	sw.cur.AutoCookie = sw.a.mgr.Settings().AutoCookie // the toolbar button changes it, not this page
	if err := sw.a.mgr.SetSettings(sw.cur); err != nil {
		sw.note, sw.noteErr = err.Error(), true
		sw.paintFoot()
		return
	}
	sw.load(sw.a.mgr.Settings())
	sw.note = "Saved."
	sw.paintFoot()
	sw.a.refresh()
}

// close asks first when there are unsaved changes
func (sw *settingsWin) close() {
	if sw.dirty() && !sw.a.ask(sw.hwnd, askOpts{title: "Close without saving?", ok: "Close without saving",
		text: "Your changes to the settings are not saved yet."}).ok {
		return
	}
	pDestroyWindow.Call(sw.hwnd)
}

func (sw *settingsWin) setTheme(v string) {
	a := sw.a
	s := a.mgr.Settings()
	s.Theme = v
	if err := a.mgr.SetSettings(s); err != nil {
		sw.note, sw.noteErr = err.Error(), true
		sw.paintFoot()
		return
	}
	sw.orig.Theme = v
	a.themeName = v
	a.applyTheme()
	a.refresh()
}

func (sw *settingsWin) fillOrder(sel int) {
	send(sw.lbOrder, LB_RESETCONTENT, 0, 0)
	for _, k := range sw.order {
		send(sw.lbOrder, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(statusBoxes[k]))))
	}
	send(sw.lbOrder, LB_SETCURSEL, uintptr(sel), 0)
}

func (sw *settingsWin) moveOrder(d int) {
	i := int(int32(send(sw.lbOrder, LB_GETCURSEL, 0, 0)))
	j := i + d
	if i < 0 || j < 0 || j >= len(sw.order) {
		return
	}
	sw.order[i], sw.order[j] = sw.order[j], sw.order[i]
	sw.fillOrder(j)
	sw.changed()
}

func (sw *settingsWin) fillCats() {
	sw.filling = true
	defer func() { sw.filling = false }()
	send(sw.lbCats, LB_RESETCONTENT, 0, 0)
	for _, c := range sw.cats {
		send(sw.lbCats, LB_ADDSTRING, 0, uintptr(unsafe.Pointer(u16(c.Name))))
	}
	if sw.catSel >= len(sw.cats) {
		sw.catSel = len(sw.cats) - 1
	}
	send(sw.lbCats, LB_SETCURSEL, uintptr(sw.catSel), 0)
	var c manager.Category
	if sw.catSel >= 0 {
		c = sw.cats[sw.catSel]
	}
	setText(sw.edits["catName"], c.Name)
	setText(sw.edits["catDone"], c.DoneDir)
	setText(sw.edits["catIncomplete"], c.IncompleteDir)
	setText(sw.edits["catM3U8"], c.M3U8Dir)
	for _, k := range []string{"catName", "catDone", "catIncomplete", "catM3U8"} {
		pEnableWindow.Call(sw.edits[k], boolPtr(sw.catSel >= 0))
	}
	name := "Normal folders"
	for _, c := range sw.cats {
		if c.ID != "" && c.ID == sw.redirect {
			name = c.Name
		}
	}
	sw.a.buttons[sw.btnRedirect].label = name
	pInvalidateRect.Call(sw.btnRedirect, 0, 0)
}

func boolPtr(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

// catEdited copies the category boxes into the chosen category
func (sw *settingsWin) catEdited(h uintptr) {
	if sw.filling || sw.catSel < 0 || sw.catSel >= len(sw.cats) {
		return
	}
	c := &sw.cats[sw.catSel]
	switch h {
	case sw.edits["catName"]:
		c.Name = getText(h)
		sw.filling = true
		send(sw.lbCats, 0x182, uintptr(sw.catSel), 0)                                    // LB_DELETESTRING
		send(sw.lbCats, 0x181, uintptr(sw.catSel), uintptr(unsafe.Pointer(u16(c.Name)))) // LB_INSERTSTRING
		send(sw.lbCats, LB_SETCURSEL, uintptr(sw.catSel), 0)
		sw.filling = false
	case sw.edits["catDone"]:
		c.DoneDir = strings.TrimSpace(getText(h))
	case sw.edits["catIncomplete"]:
		c.IncompleteDir = strings.TrimSpace(getText(h))
	case sw.edits["catM3U8"]:
		c.M3U8Dir = strings.TrimSpace(getText(h))
	}
}

func (sw *settingsWin) redirectMenu() {
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)
	flag := func(on bool) uintptr {
		if on {
			return MF_CHECKED
		}
		return 0
	}
	pAppendMenu.Call(m, MF_STRING|flag(sw.redirect == ""), 1, uintptr(unsafe.Pointer(u16("Normal folders"))))
	for i, c := range sw.cats {
		f := flag(c.ID != "" && c.ID == sw.redirect)
		if c.ID == "" {
			f |= MF_GRAYED // a new category gets its id when saved
		}
		pAppendMenu.Call(m, MF_STRING|f, uintptr(10+i), uintptr(unsafe.Pointer(u16(c.Name))))
	}
	r := windowRect(sw.btnRedirect)
	cmd, _, _ := pTrackPopupMenu.Call(m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(r.Left), uintptr(r.Bottom+sc(2)), 0, sw.hwnd, 0)
	switch {
	case cmd == 1:
		sw.redirect = ""
	case cmd >= 10 && int(cmd)-10 < len(sw.cats):
		sw.redirect = sw.cats[cmd-10].ID
	default:
		return
	}
	sw.fillCats()
	sw.changed()
}

func (sw *settingsWin) testPatterns() {
	var pats []string
	for _, l := range strings.Split(strings.ReplaceAll(getText(sw.edits["patterns"]), "\r\n", "\n"), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			pats = append(pats, l)
		}
	}
	found, err := manager.TryPatterns(pats, strings.ReplaceAll(getText(sw.edits["test"]), "\r\n", "\n"))
	switch {
	case err != nil:
		sw.testOut.text = err.Error()
	case len(found) == 0:
		sw.testOut.text = "No links found."
	default:
		var lines []string
		for _, f := range found {
			lines = append(lines, f.Link)
		}
		sw.testOut.text = "Found " + plural(len(lines), "link", "links") + ":\n" + strings.Join(lines, "\n")
	}
	sw.layout()
}

// ---------------- layout and painting ----------------

const (
	navW    = 200
	footH   = 68
	pagePad = 28
	pageMax = 640
)

func (sw *settingsWin) layout() {
	r := clientRect(sw.hwnd)
	if r.Right == 0 {
		return
	}
	y := sc(20)
	for _, b := range sw.nav {
		moveWindow(b, sc(12), y, sc(navW)-sc(24), sc(36))
		y += sc(38)
	}
	fy := r.Bottom - sc(footH) + sc(16)
	moveWindow(sw.btnSave, r.Right-sc(24)-sc(140), fy, sc(140), sc(36))
	moveWindow(sw.btnClose, r.Right-sc(24)-sc(140)-sc(8)-sc(110), fy, sc(110), sc(36))
	moveWindow(sw.panel, sc(navW), 0, r.Right-sc(navW), r.Bottom-sc(footH))
	sw.layoutPage()
}

// layoutPage places the shown page and redraws it once. Drawing is off meanwhile, or every control would show up
// on its own as it moves (a flicker on every page switch and scroll).
func (sw *settingsWin) layoutPage() {
	send(sw.panel, WM_SETREDRAW, 0, 0)
	w := clientRect(sw.panel).Right
	sw.placePage()
	if clientRect(sw.panel).Right != w {
		sw.placePage() // the scroll bar came or went: wrap the text again for the width it left
	}
	send(sw.panel, WM_SETREDRAW, 1, 0)
	pRedrawWindow.Call(sw.panel, 0, 0, 0x1|0x4|0x80|0x100) // RDW_INVALIDATE|RDW_ERASE|RDW_ALLCHILDREN|RDW_UPDATENOW
}

// placePage places the shown page's items top to bottom, moved up by the scroll
func (sw *settingsWin) placePage() {
	pr := clientRect(sw.panel)
	x0 := sc(pagePad)
	full := imin(pr.Right-2*sc(pagePad), sc(pageMax))
	y := sc(24)
	gap := sc(8)
	var prev *sItem
	shown := sw.items[:0:0]
	for _, it := range sw.items {
		if it.page == sw.page {
			shown = append(shown, it)
		} else if it.h != 0 {
			show(it.h, SW_HIDE)
		}
	}
	for i, it := range shown {
		switch it.kind {
		case itHeading:
			it.x, it.y, it.w, it.hh = x0, y, full, sc(30)
			y += it.hh + sc(12)
		case itText:
			if prev != nil && prev.kind != itHeading {
				y += sc(8)
			}
			it.x, it.y, it.w, it.hh = x0, y, full, sc(22)
			y += it.hh + sc(4)
		case itHelp:
			it.hh = 0
			if it.text != "" {
				it.hh = textHeight(sw.hwnd, it.text, sw.a.f.small, full)
			}
			it.x, it.y, it.w = x0, y, full
			if it.hh > 0 {
				y += it.hh + sc(14)
			}
		case itCtrl:
			w := full
			if it.width > 0 {
				w = sc(it.width)
			}
			if it.width < 0 { // the line less the controls after it on the line
				for _, n := range shown[i+1:] {
					if !n.row {
						break
					}
					w -= sc(n.width) + gap
				}
			}
			h := sc(it.height)
			if it.height == 0 { // a check box: as tall as its label wraps to
				h = imax(sc(26), textHeight(sw.hwnd, sw.a.buttons[it.h].label, sw.a.f.ui, w-sc(28))+sc(8))
			}
			if it.row && prev != nil && prev.kind == itCtrl {
				it.x, it.y = prev.x+prev.w+gap, prev.y
				if b := sw.a.buttons[it.h]; b != nil && b.kind == kindSegment {
					it.x -= gap // the parts of a joined choice touch
				}
				if prev.frame {
					it.x += sc(8)
				}
			} else {
				if prev != nil && prev.kind == itCtrl {
					y += sc(4)
				}
				it.x, it.y = x0, y
			}
			it.w, it.hh = w, h
			if it.frame {
				it.w -= sc(8)
			}
			if bottom := it.y + h + sc(8); bottom > y {
				y = bottom
			}
		}
		prev = it
	}
	sw.contentH = y + sc(24)
	maxScroll := imax(sw.contentH-pr.Bottom, 0)
	sw.scroll = imax(imin(sw.scroll, maxScroll), 0)
	si := scrollInfo{Mask: 0x1 | 0x2 | 0x4, Max: sw.contentH - 1, Page: uint32(pr.Bottom), Pos: sw.scroll} // SIF_RANGE|SIF_PAGE|SIF_POS
	si.Size = uint32(unsafe.Sizeof(si))
	pSetScrollInfo.Call(sw.panel, 1, uintptr(unsafe.Pointer(&si)), 1)
	for _, it := range shown {
		if it.h == 0 {
			continue
		}
		y := it.y - sw.scroll
		if it.frame { // the text sits inside the drawn box
			lines := it.height > 34
			top := sc(7)
			if !lines {
				top = (it.hh - sc(20)) / 2
			}
			moveWindow(it.h, it.x+sc(10), y+top, it.w-sc(14), it.hh-top-sc(6))
		} else {
			moveWindow(it.h, it.x, y, it.w, it.hh)
		}
		show(it.h, SW_SHOW)
	}
}

func (sw *settingsWin) showPage(p int) {
	sw.page, sw.scroll = p, 0
	for _, b := range sw.nav {
		pInvalidateRect.Call(b, 0, 0)
	}
	sw.layoutPage()
}

func (sw *settingsWin) paintFoot() {
	r := clientRect(sw.hwnd)
	fr := RECT{0, r.Bottom - sc(footH), r.Right, r.Bottom}
	pInvalidateRect.Call(sw.hwnd, uintptr(unsafe.Pointer(&fr)), 0)
}

func (sw *settingsWin) paint(hdc uintptr) {
	r := clientRect(sw.hwnd)
	fill(hdc, r, pal.bg)
	fill(hdc, RECT{sc(navW) - 1, 0, sc(navW), r.Bottom - sc(footH)}, pal.border)
	fill(hdc, RECT{0, r.Bottom - sc(footH), r.Right, r.Bottom - sc(footH) + 1}, pal.border)
	if sw.note != "" {
		c := pal.text2
		if sw.noteErr {
			c = pal.err
		}
		nr := RECT{sc(24), r.Bottom - sc(footH), r.Right - sc(300), r.Bottom}
		drawText(hdc, sw.note, nr, c, sw.a.f.ui, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
}

func (sw *settingsWin) paintPanel(hdc uintptr) {
	r := clientRect(sw.panel)
	fill(hdc, r, pal.bg)
	a := sw.a
	for _, it := range sw.items {
		if it.page != sw.page {
			continue
		}
		y := it.y - sw.scroll
		box := RECT{it.x, y, it.x + it.w, y + it.hh}
		switch it.kind {
		case itHeading:
			drawText(hdc, it.text, box, pal.text, a.f.title, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
		case itText:
			drawText(hdc, it.text, box, pal.text, a.f.strong, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
		case itHelp:
			drawText(hdc, it.text, box, pal.text2, a.f.small, DT_LEFT|DT_WORDBREAK)
		case itCtrl:
			if it.frame {
				edge := pal.border
				if focused() == it.h {
					edge = pal.accent
				}
				face := pal.list
				if r, _, _ := user32.NewProc("IsWindowEnabled").Call(it.h); r == 0 {
					face = pal.bg
				}
				roundRect(hdc, box, face, edge, 8)
			} else if it.h == sw.lbOrder || it.h == sw.lbCats {
				out := RECT{box.Left - 1, box.Top - 1, box.Right + 1, box.Bottom + 1}
				roundRect(hdc, out, pal.list, pal.border, 4)
			}
		}
	}
}

func (sw *settingsWin) drawListItem(d *DRAWITEMSTRUCT) {
	if int32(d.ItemID) < 0 {
		fill(d.Hdc, d.Rc, pal.list)
		return
	}
	text := ""
	switch d.HwndItem {
	case sw.lbOrder:
		if int(d.ItemID) < len(sw.order) {
			text = fmt.Sprintf("%d   %s", d.ItemID+1, statusBoxes[sw.order[d.ItemID]])
		}
	case sw.lbCats:
		if int(d.ItemID) < len(sw.cats) {
			text = sw.cats[d.ItemID].Name
		}
	}
	bg, tc := pal.list, pal.text
	if d.ItemState&ODS_SELECTED != 0 {
		bg = pal.raised
	}
	fill(d.Hdc, d.Rc, bg)
	if d.ItemState&ODS_SELECTED != 0 {
		fill(d.Hdc, RECT{d.Rc.Left, d.Rc.Top + sc(6), d.Rc.Left + sc(3), d.Rc.Bottom - sc(6)}, pal.accent)
	}
	tr := RECT{d.Rc.Left + sc(14), d.Rc.Top, d.Rc.Right - sc(8), d.Rc.Bottom}
	drawText(d.Hdc, text, tr, tc, sw.a.f.ui, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

// ---------------- window procedures ----------------

func (a *App) settingsProc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	sw := a.sw
	if sw == nil || sw.hwnd != h && sw.hwnd != 0 {
		r, _, _ := pDefWindowProc.Call(h, uintptr(msg), wp, lp)
		return r
	}
	switch msg {
	case WM_SIZE:
		if sw.panel != 0 {
			sw.layout()
		}
		return 0
	case WM_GETMINMAXINFO:
		(*MINMAXINFO)(unsafe.Pointer(lp)).MinTrackSize = POINT{sc(720), sc(480)}
		return 0
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := pBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		sw.paint(hdc)
		pEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_DRAWITEM:
		a.drawButton((*DRAWITEMSTRUCT)(unsafe.Pointer(lp)))
		return 1
	case WM_COMMAND:
		switch {
		case lp == sw.btnSave:
			sw.save()
		case lp == sw.btnClose:
			sw.close()
		default:
			for i, b := range sw.nav {
				if lp == b {
					sw.showPage(i)
				}
			}
		}
		return 0
	case WM_CLOSE:
		sw.close()
		return 0
	case WM_DESTROY:
		for _, it := range sw.items {
			delete(a.buttons, it.h)
		}
		for _, b := range append(sw.nav[:], sw.btnSave, sw.btnClose) {
			delete(a.buttons, b)
		}
		a.sw = nil
		if !a.quitting {
			pSetForeground.Call(a.hwnd)
		}
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, uintptr(msg), wp, lp)
	return r
}

func (a *App) panelProc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	sw := a.sw
	if sw == nil || sw.panel != h && sw.panel != 0 {
		r, _, _ := pDefWindowProc.Call(h, uintptr(msg), wp, lp)
		return r
	}
	switch msg {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := pBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		sw.paintPanel(hdc)
		pEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_CTLCOLOREDIT, WM_CTLCOLORLISTBOX:
		pSetTextColor.Call(wp, uintptr(pal.text))
		pSetBkColor.Call(wp, uintptr(pal.list))
		return a.brList
	case WM_CTLCOLORSTATIC: // a disabled edit
		pSetTextColor.Call(wp, uintptr(pal.muted))
		pSetBkColor.Call(wp, uintptr(pal.bg))
		return a.brBg
	case WM_MEASUREITEM:
		(*MEASUREITEMSTRUCT)(unsafe.Pointer(lp)).ItemHeight = uint32(sc(30))
		return 1
	case WM_DRAWITEM:
		a.drawButton((*DRAWITEMSTRUCT)(unsafe.Pointer(lp)))
		return 1
	case 0x0115, 0x020A: // WM_VSCROLL, WM_MOUSEWHEEL
		pr := clientRect(h)
		pos := sw.scroll
		if msg == 0x020A {
			pos -= int32(int16(wp>>16)) * sc(48) / 120
		} else {
			switch wp & 0xFFFF {
			case 0: // SB_LINEUP
				pos -= sc(40)
			case 1:
				pos += sc(40)
			case 2: // SB_PAGEUP
				pos -= pr.Bottom
			case 3:
				pos += pr.Bottom
			case 4, 5: // SB_THUMBPOSITION, SB_THUMBTRACK
				pos = int32(int16(wp >> 16))
				if sw.contentH > 32767 {
					pos = pos * sw.contentH / 32767
				}
			}
		}
		if pos != sw.scroll {
			sw.scroll = pos
			sw.layoutPage()
		}
		return 0
	case WM_COMMAND:
		code := wp >> 16
		switch {
		case code == EN_CHANGE:
			if strings.HasPrefix(sw.editKey(lp), "cat") {
				sw.catEdited(lp)
			}
			sw.changed()
		case code == 0x100 || code == 0x200: // EN_SETFOCUS, EN_KILLFOCUS: the box shows focus
			pInvalidateRect.Call(h, 0, 0)
		case lp == sw.lbCats && code == LBN_SELCHANGE:
			sw.catSel = int(int32(send(sw.lbCats, LB_GETCURSEL, 0, 0)))
			sw.fillCats()
		case code == BN_CLICKED || code == BN_DOUBLECLICKED:
			if key, ok := sw.browse[lp]; ok {
				sw.pickFolder(key)
			} else if which, ok := sw.open[lp]; ok {
				dir, err := a.mgr.Dir(which)
				if err == nil {
					err = a.o.OpenFolder(dir)
				}
				if err != nil {
					sw.note, sw.noteErr = err.Error(), true
					sw.paintFoot()
				}
			} else if f := sw.actions[lp]; f != nil {
				f()
			}
		}
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, uintptr(msg), wp, lp)
	return r
}

func (sw *settingsWin) editKey(h uintptr) string {
	for k, e := range sw.edits {
		if e == h {
			return k
		}
	}
	return ""
}

// pickFolder shows the folder picker without stopping the window, then fills the box
func (sw *settingsWin) pickFolder(key string) {
	a := sw.a
	start := strings.TrimSpace(getText(sw.edits[key]))
	go func() {
		var dir string
		err := crash.Do("the folder picker", func() (err error) { dir, err = a.o.PickFolder(start); return err })
		a.runOnUI(func() {
			if a.sw != sw {
				return
			}
			if err != nil {
				sw.note, sw.noteErr = err.Error(), true
				sw.paintFoot()
				return
			}
			if dir != "" {
				setText(sw.edits[key], dir)
			}
		})
	}()
}
