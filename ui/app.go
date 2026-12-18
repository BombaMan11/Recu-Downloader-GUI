//go:build windows

// Package ui is Recurbate's native window (Windows): the link box, the toolbar, the download table, Settings, the
// tray icon and the dialogs. It talks to the manager directly; the web page in package server is only used when the
// program runs without a window (-no-window, the demo).
package ui

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"Recurbate/crash"
	"Recurbate/manager"
)

// guarded makes a window procedure callback: a panic in it is logged to crash.log and shown, and the window carries on
func (a *App) guarded(proc func(h uintptr, msg uint32, wp, lp uintptr) uintptr) uintptr {
	return syscall.NewCallback(func(h uintptr, msg uint32, wp, lp uintptr) (r uintptr) {
		defer func() {
			if crash.Log("the window", recover()) {
				a.crashed()
				r, _, _ = pDefWindowProc.Call(h, uintptr(msg), wp, lp)
			}
		}()
		return proc(h, msg, wp, lp)
	})
}

// guardedSub is guarded for a control's subclass procedure
func (a *App) guardedSub(proc func(h, msg, wp, lp, id, ref uintptr) uintptr) uintptr {
	return syscall.NewCallback(func(h, msg, wp, lp, id, ref uintptr) (r uintptr) {
		defer func() {
			if crash.Log("a control", recover()) {
				a.crashed()
				r, _, _ = pDefSubclassProc.Call(h, msg, wp, lp)
			}
		}()
		return proc(h, msg, wp, lp, id, ref)
	})
}

// crashed tells the user a bug was caught
func (a *App) crashed() {
	a.toast("Something went wrong, but Recurbate carried on. Details are in crash.log next to the program.", "error")
}

// Options are what the window needs from main
type Options struct {
	Manager       *manager.Manager
	Tag           string
	OpenFolder    func(path string) error
	RevealFile    func(path string) error
	PickFolder    func(start string) (string, error) // "" = cancelled
	ReadClipboard func() (string, error)
}

const (
	mainClass     = "RecurbateCCMain"
	settingsClass = "RecurbateCCSettings"
	dialogClass   = "RecurbateCCDialog"

	msgRun  = WM_APP + 1 // run the functions queued by background work
	msgSel  = WM_APP + 2 // the table selection changed
	msgTray = WM_APP + 3 // tray icon mouse event
	msgShow = WM_APP + 4 // a second copy was started: show this one
	msgCols = WM_APP + 5 // a column was resized

	timerTick = 1
)

// button kinds (all owner-drawn)
const (
	kindTool    = iota // toolbar: icon and label, flat until hovered
	kindIcon           // icon only, flat until hovered; pressed while on
	kindPrimary        // the one main action (Add)
	kindButton         // secondary
	kindSegment        // one part of a joined choice
	kindCheck          // check box with a label
	kindNav            // Settings page list
	kindDrop           // a choice that opens a menu (category)
)

type button struct {
	kind   int
	label  string
	icon   string
	on     func() bool // pressed / ticked / chosen
	dim    func() bool // drawn muted (needs a selection first)
	seg    int         // kindSegment: 0 first, 1 middle, 2 last
	banner bool        // sits on a banner: its corners show the banner's colour, not the window's
	danger bool
}

type notice struct {
	text, level string
	until       time.Time
}

type App struct {
	o   Options
	mgr *manager.Manager

	hwnd, list, header, urlEdit, search, tips                       uintptr
	btnCat, btnAdd, btnListen, btnCookie, btnSettings, btnQuit      uintptr
	btnAutoCookie                                                   uintptr
	btnCreds, btnRecovery, btnExpand                                uintptr
	modeBtns                                                        [3]uintptr
	tools                                                           []toolBtn
	seps                                                            []int32 // toolbar hairlines
	f                                                               fonts
	brBg, brList                                                    uintptr
	icon, iconSm                                                    uintptr
	buttons                                                         map[uintptr]*button
	textColor                                                       map[uintptr]func() uint32
	hot                                                             uintptr
	btnProc                                                         uintptr
	urlRect, searchRect, credsRect, recRect, statusRect, noticeRect RECT

	snap        *manager.Snapshot
	ver         uint64
	view        []*entry
	sel         map[int64]bool
	selGroups   map[string]bool // group rows selected at the last sync
	sort        sortState
	searchText  string
	open        map[string]bool
	hotRow      int
	adjusting   bool
	selPending  bool
	colsKey     string
	lastNotice  int64
	lastLink    int64
	linksSeen   bool
	addCat      string
	themeName   string
	note        notice
	serverIndex map[string]int

	sw  *settingsWin
	dlg *dialog

	inTray, quitting bool

	mu    sync.Mutex
	queue []func()
}

type toolBtn struct {
	h        uintptr
	action   string
	needsSel bool
}

// AlreadyRunning: only one window per data folder. A second start shows the running one (also out of the tray) and
// returns true; main then exits. The mutex stays held until this process ends.
func AlreadyRunning(base, exe string) bool {
	name := "RecurbateCC:" + strings.ToLower(strings.ReplaceAll(base, `\`, "/"))
	if _, _, e := pCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(u16(name)))); e == syscall.Errno(183) { // ERROR_ALREADY_EXISTS
		if h := windowOfExe(mainClass, exe); h != 0 {
			post(h, msgShow, 0, 0)
		}
		return true
	}
	return false
}

// Run shows the window and returns when it is closed. Stopping the downloads is up to the caller.
func Run(o Options) {
	runtime.LockOSThread() // all window work stays on this thread
	defer runtime.UnlockOSThread()
	pSetProcessDPIAware.Call()
	if d, _, _ := pGetDpiForSystem.Call(); d != 0 {
		dpi = uint32(d)
	}
	hInstance, _, _ = pGetModuleHandle.Call(0)
	icc := [2]uint32{8, 0x1 | 0x4000 | 0x8} // ICC_LISTVIEW_CLASSES | ICC_STANDARD_CLASSES | ICC_BAR_CLASSES (tooltips)
	pInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

	a := &App{o: o, mgr: o.Manager, buttons: map[uintptr]*button{}, textColor: map[uintptr]func() uint32{},
		sel: map[int64]bool{}, selGroups: map[string]bool{}, open: map[string]bool{}, sort: sortState{col: -1},
		hotRow: -1, serverIndex: map[string]int{}}
	a.create()
	a.loop()
}

func (a *App) loop() {
	var m MSG
	for {
		if r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		if a.filter(&m) {
			continue
		}
		if a.sw != nil {
			if r, _, _ := pIsDialogMessage.Call(a.sw.hwnd, uintptr(unsafe.Pointer(&m))); r != 0 {
				continue
			}
		}
		if r, _, _ := pIsDialogMessage.Call(a.hwnd, uintptr(unsafe.Pointer(&m))); r != 0 {
			continue
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// filter handles the keys that work everywhere; true = handled
func (a *App) filter(m *MSG) (handled bool) {
	defer func() { // runs outside any window procedure, so it needs its own guard
		if crash.Log("a keyboard shortcut", recover()) {
			a.crashed()
			handled = true
		}
	}()
	if m.Message != WM_KEYDOWN {
		return false
	}
	ctrl := keyDown(VK_CONTROL)
	switch {
	case m.WParam == 'Q' && ctrl: // Ctrl+Q quits from any window, even with Close to tray on, after asking
		if a.dlg == nil {
			a.confirmQuit()
		} else if a.dlg.o.inWindow { // a second Ctrl+Q answers Quit
			a.dlg.finish(true)
		}
		return true
	case m.WParam == VK_RETURN && ctrl && m.Hwnd == a.urlEdit:
		a.addLinks()
		return true
	case m.WParam == 'A' && ctrl && isEdit(m.Hwnd):
		send(m.Hwnd, EM_SETSEL, 0, ^uintptr(0))
		return true
	case m.WParam == VK_ESCAPE && m.Hwnd == a.search && getText(a.search) != "":
		setText(a.search, "")
		return true
	}
	return false
}

func isEdit(h uintptr) bool {
	buf := make([]uint16, 16)
	user32.NewProc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&buf[0])), 16)
	return strings.EqualFold(syscall.UTF16ToString(buf), "Edit")
}

func (a *App) loadIcon(size int32) uintptr {
	for _, name := range []uintptr{uintptr(unsafe.Pointer(u16("APP"))), 1} {
		if h, _, _ := pLoadImage.Call(hInstance, name, 1, uintptr(size), uintptr(size), 0); h != 0 { // IMAGE_ICON
			return h
		}
	}
	return 0
}

func (a *App) create() {
	a.themeName = a.mgr.Settings().Theme
	a.pickPalette()
	setAppDarkMode(pal.dark) // before any window exists, so scrollbars and menus come out right
	startGdiplus()
	a.f = makeFonts()
	a.brBg, a.brList = brush(pal.bg), brush(pal.list)
	a.icon, a.iconSm = a.loadIcon(sc(32)), a.loadIcon(sc(16))
	cursor, _, _ := pLoadCursor.Call(0, 32512) // IDC_ARROW
	for _, c := range []struct {
		name string
		proc func(h uintptr, msg uint32, wp, lp uintptr) uintptr
	}{{mainClass, a.mainProc}, {settingsClass, a.settingsProc}, {dialogClass, a.dialogProc}} {
		wc := WNDCLASSEX{WndProc: a.guarded(c.proc), Instance: hInstance, Icon: a.icon, IconSm: a.iconSm,
			Cursor: cursor, ClassName: u16(c.name)}
		wc.Size = uint32(unsafe.Sizeof(wc))
		pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc)))
	}

	// a size that fits the screen: 1360 x 800 at 100%, less on a small screen
	sw, _, _ := pGetSystemMetrics.Call(16) // SM_CXFULLSCREEN
	sh, _, _ := pGetSystemMetrics.Call(17)
	w, h := imin(sc(1360), int32(sw)*92/100), imin(sc(800), int32(sh)*90/100)
	title := "Recurbate"
	if a.o.Tag != "" && a.o.Tag != "dev" {
		title += " " + a.o.Tag
	}
	a.hwnd = createWindow(0, mainClass, title, WS_OVERLAPPEDWINDOW|WS_CLIPCHILDREN, (int32(sw)-w)/2, (int32(sh)-h)/2, w, h, 0, 0)
	a.btnProc = a.guardedSub(a.btnSubclass)
	a.tips = createWindow(WS_EX_TOPMOST, "tooltips_class32", "", WS_POPUP|TTS_ALWAYSTIP|TTS_NOPREFIX, 0, 0, 0, 0, a.hwnd, 0)
	send(a.tips, TTM_SETMAXWIDTH, 0, uintptr(sc(360)))

	// the link box, its category and Add, Search, and the four icons on the right
	a.urlEdit = createWindow(0, "EDIT", "", WS_CHILD|WS_VISIBLE|WS_TABSTOP|WS_VSCROLL|ES_MULTILINE|ES_AUTOVSCROLL|ES_WANTRETURN|ES_NOHIDESEL,
		0, 0, 0, 0, a.hwnd, 10)
	send(a.urlEdit, WM_SETFONT, a.f.ui, 0)
	send(a.urlEdit, EM_SETLIMITTEXT, 0, 0)
	pSetWindowSubclass.Call(a.urlEdit, a.guardedSub(a.cueSubclass), 3, 0)
	a.btnCat = a.addButton(a.hwnd, 11, "No category", &button{kind: kindDrop})
	a.addTip(a.btnCat, "Category for the links in the box")
	a.btnAdd = a.addButton(a.hwnd, 12, "Add to list", &button{kind: kindPrimary})
	a.addTip(a.btnAdd, "Add the links in the box (Ctrl+Enter)")
	a.search = createWindow(0, "EDIT", "", WS_CHILD|WS_VISIBLE|WS_TABSTOP|ES_AUTOHSCROLL, 0, 0, 0, 0, a.hwnd, 13)
	send(a.search, WM_SETFONT, a.f.ui, 0)
	send(a.search, EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(u16("Search names"))))
	a.btnListen = a.addButton(a.hwnd, 14, "Link listener", &button{kind: kindIcon, icon: icoClip,
		on: func() bool { return a.snap != nil && a.snap.Listener.Enabled }})
	a.addTip(a.btnListen, "Link listener")
	a.btnAutoCookie = a.addButton(a.hwnd, 21, "Auto Import Cookies from Clipboard", &button{kind: kindIcon, icon: icoAutoKey,
		on: func() bool { return a.snap != nil && a.snap.AutoCookie }})
	a.addTip(a.btnAutoCookie, "Auto Import Cookies from Clipboard")
	a.btnCookie = a.addButton(a.hwnd, 15, "Replace cookie", &button{kind: kindIcon, icon: icoKey})
	a.addTip(a.btnCookie, "Replace cookie: use the text you last copied")
	a.btnSettings = a.addButton(a.hwnd, 16, "Settings", &button{kind: kindIcon, icon: icoSettings})
	a.addTip(a.btnSettings, "Settings")
	a.btnQuit = a.addButton(a.hwnd, 17, "Shut down", &button{kind: kindIcon, icon: icoPower})
	a.addTip(a.btnQuit, "Shut down Recurbate (Ctrl+Q)")
	a.btnCreds = a.addButton(a.hwnd, 18, "Open settings", &button{kind: kindButton, banner: true})
	a.btnRecovery = a.addButton(a.hwnd, 19, "Dismiss", &button{kind: kindButton, banner: true})

	// the toolbar
	noSel := func() bool { return len(a.sel) == 0 }
	for i, t := range []struct {
		action, icon, label, tip string
		needs                    bool
	}{
		{"start", icoPlay, "Start", "Start the selected rows (they follow the mode)", true},
		{"pause", icoPause, "Pause", "Pause the selected rows", true},
		{"forcestart", icoBolt, "Force", "Force start: start the selected rows now, whatever the mode", true},
		{"|", "", "", "", false},
		{"startall", icoPlay, "Start all", "Start all rows", false},
		{"pauseall", icoPause, "Pause all", "Pause all rows", false},
		{"forcestartall", icoBolt, "Force all", "Start every active row now, whatever the mode", false},
		{"|", "", "", "", false},
		{"top", icoTop, "", "Move to top", true},
		{"up", icoUp, "", "Move up", true},
		{"down", icoDown, "", "Move down", true},
		{"bottom", icoBottom, "", "Move to bottom", true},
		{"|", "", "", "", false},
		{"m3u8", icoPlaylist, "", "Get playlist: save only the .m3u8 playlist of the selected rows", true},
		{"expand", icoExpand, "", "Show the parts of every group, or hide them all when every group is open", false},
		{"remove", icoTrash, "", "Remove the selected rows from the list (asks first)", true},
		{"uniqueservers", icoSwap, "", "Unique servers: every row on the same server as the row above it asks for another server (up to Tries times, Settings → Experimental)", false},
		{"clearcompleted", icoBroom, "", "Clear finished: remove finished rows from the list (the videos stay in the Done folder)", false},
		{"opendone", icoFolder, "", "Open the Done folder", false},
	} {
		if t.action == "|" {
			a.tools = append(a.tools, toolBtn{action: "|"})
			continue
		}
		b := &button{kind: kindTool, icon: t.icon}
		if t.label == "" {
			b.kind = kindIcon
		}
		if t.needs {
			b.dim = noSel
		}
		h := a.addButton(a.hwnd, uintptr(100+i), t.label, b)
		a.addTip(h, t.tip)
		a.tools = append(a.tools, toolBtn{h: h, action: t.action, needsSel: t.needs})
		if t.action == "expand" {
			a.btnExpand = h
		}
	}
	for i, m := range []struct{ mode, label, tip string }{
		{"normal", "Normal", "Every active row downloads at the same time"},
		{"hybrid", "Hybrid", "One download per server, different servers at the same time"},
		{"series", "Series", "One download at a time, top to bottom"},
	} {
		mode := m.mode
		a.modeBtns[i] = a.addButton(a.hwnd, uintptr(130+i), m.label, &button{kind: kindSegment, seg: i,
			on: func() bool { return a.snap != nil && a.snap.Mode == mode }})
		a.addTip(a.modeBtns[i], m.tip)
	}

	a.createList()
	a.applyTheme()
	a.apply(a.mgr.Snapshot())
	a.layout()
	showPainted(a.hwnd, SW_SHOWNORMAL)
	pSetFocus.Call(a.urlEdit)
	pSetTimer.Call(a.hwnd, timerTick, 250, 0)
}

func (a *App) addButton(parent, id uintptr, label string, b *button) uintptr {
	h := createWindow(0, "BUTTON", label, WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_OWNERDRAW, 0, 0, 0, 0, parent, id)
	send(h, WM_SETFONT, a.f.ui, 0)
	b.label = label
	a.buttons[h] = b
	pSetWindowSubclass.Call(h, a.btnProc, 2, 0) // hover
	return h
}

func (a *App) addTip(h uintptr, text string) {
	ti := TOOLINFO{Flags: TTF_IDISHWND | TTF_SUBCLASS, Hwnd: a.hwnd, ID: h, Text: u16(text)}
	ti.Size = uint32(unsafe.Sizeof(ti))
	send(a.tips, TTM_ADDTOOL, 0, uintptr(unsafe.Pointer(&ti)))
}

func (a *App) setTip(h uintptr, text string) {
	ti := TOOLINFO{Hwnd: a.hwnd, ID: h, Text: u16(text), Flags: TTF_IDISHWND}
	ti.Size = uint32(unsafe.Sizeof(ti))
	send(a.tips, TTM_UPDATETEXT, 0, uintptr(unsafe.Pointer(&ti)))
}

// ---------------- theme ----------------

func (a *App) pickPalette() {
	switch a.themeName {
	case "light":
		pal = lightPal
	case "dark":
		pal = darkPal
	default:
		if systemDark() {
			pal = darkPal
		} else {
			pal = lightPal
		}
	}
}

// applyTheme repaints every window in the palette the theme setting picks
func (a *App) applyTheme() {
	a.pickPalette()
	setAppDarkMode(pal.dark)
	pDeleteObject.Call(a.brBg)
	pDeleteObject.Call(a.brList)
	a.brBg, a.brList = brush(pal.bg), brush(pal.list)
	themeFrame(a.hwnd)
	themeControl(a.list, "Explorer")
	themeControl(a.header, "ItemsView")
	themeControl(a.urlEdit, "Explorer")
	themeControl(a.tips, "Explorer")
	send(a.list, LVM_SETBKCOLOR, 0, uintptr(pal.list))
	send(a.list, LVM_SETTEXTBKCOLOR, 0, uintptr(pal.list))
	send(a.list, LVM_SETTEXTCOLOR, 0, uintptr(pal.text))
	if a.sw != nil {
		a.sw.theme()
	}
	for _, h := range []uintptr{a.hwnd, a.swHwnd()} {
		if h != 0 {
			pRedrawWindow.Call(h, 0, 0, 0x1|0x4|0x80|0x400) // RDW_INVALIDATE|RDW_ERASE|RDW_ALLCHILDREN|RDW_FRAME
		}
	}
}

func (a *App) swHwnd() uintptr {
	if a.sw == nil {
		return 0
	}
	return a.sw.hwnd
}

// ---------------- layout ----------------

const (
	margin  = 12
	topH    = 76 // the link box
	rightW  = 252
	bannerH = 40
	toolH   = 32
	statusH = 32
)

func (a *App) layout() {
	r := clientRect(a.hwnd)
	if r.Right == 0 {
		return
	}
	w, h := r.Right, r.Bottom
	m := sc(margin)
	// top: the link box, then [category][Add] over [Search], then the 3 x 2 icons
	iconsX := w - m - sc(32)*3 - sc(4)*2
	rightX := iconsX - sc(12) - sc(rightW)
	a.urlRect = RECT{m, m, rightX - sc(12), m + sc(topH)}
	moveWindow(a.urlEdit, a.urlRect.Left+sc(10), a.urlRect.Top+sc(6), a.urlRect.Right-a.urlRect.Left-sc(12), a.urlRect.Bottom-a.urlRect.Top-sc(12))
	addW := sc(96)
	moveWindow(a.btnCat, rightX, m, sc(rightW)-addW-sc(8), sc(34))
	moveWindow(a.btnAdd, rightX+sc(rightW)-addW, m, addW, sc(34))
	a.searchRect = RECT{rightX, m + sc(42), rightX + sc(rightW), m + sc(76)}
	fh := sc(20)
	moveWindow(a.search, a.searchRect.Left+sc(10), (a.searchRect.Top+a.searchRect.Bottom-fh)/2, sc(rightW)-sc(20), fh)
	for i, b := range []uintptr{a.btnListen, a.btnAutoCookie, a.btnCookie, a.btnSettings, a.btnQuit} {
		moveWindow(b, iconsX+int32(i%3)*(sc(32)+sc(4)), m+int32(i/3)*sc(42), sc(32), sc(34))
	}

	// banners
	y := m + sc(topH) + sc(12)
	a.credsRect, a.recRect = RECT{}, RECT{}
	for _, bn := range []struct {
		on  bool
		r   *RECT
		btn uintptr
	}{{a.snap != nil && a.snap.NeedCreds, &a.credsRect, a.btnCreds}, {a.snap != nil && a.snap.Recovery != "", &a.recRect, a.btnRecovery}} {
		showIf(bn.btn, bn.on)
		if !bn.on {
			continue
		}
		*bn.r = RECT{m, y, w - m, y + sc(bannerH)}
		moveWindow(bn.btn, w-m-sc(8)-sc(120), y+sc(5), sc(120), sc(30))
		y += sc(bannerH) + sc(8)
	}

	// toolbar
	hdc, _, _ := user32.NewProc("GetDC").Call(a.hwnd)
	x := m
	a.seps = a.seps[:0]
	for _, t := range a.tools {
		if t.action == "|" {
			a.seps = append(a.seps, x+sc(6))
			x += sc(13)
			continue
		}
		if !visible(t.h) && t.h == a.btnExpand {
			continue
		}
		b := a.buttons[t.h]
		bw := sc(32)
		if b.kind == kindTool {
			bw = sc(10+16+6+10) + textWidth(hdc, b.label, a.f.ui)
		}
		moveWindow(t.h, x, y, bw, sc(toolH))
		x += bw + sc(2)
	}
	segW := sc(68)
	for i, b := range a.modeBtns {
		moveWindow(b, w-m-segW*int32(3-i), y, segW, sc(toolH))
	}
	user32.NewProc("ReleaseDC").Call(a.hwnd, hdc)

	// table and status bar
	listTop := y + sc(toolH) + sc(10)
	a.statusRect = RECT{0, h - sc(statusH), w, h}
	moveWindow(a.list, 0, listTop+1, w, a.statusRect.Top-listTop-1)
	a.fitColumns()
	pRedrawWindow.Call(a.hwnd, 0, 0, 0x1|0x4) // RDW_INVALIDATE|RDW_ERASE: the frames move with the size
}

// ---------------- painting what the controls don't cover ----------------

func (a *App) paintMain(hdc uintptr) {
	r := clientRect(a.hwnd)
	// draw into a bitmap first and copy it in one go, so resizing doesn't flicker
	screen := hdc
	mem, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(hdc)
	bmp, _, _ := gdi32.NewProc("CreateCompatibleBitmap").Call(hdc, uintptr(r.Right), uintptr(r.Bottom))
	old, _, _ := pSelectObject.Call(mem, bmp)
	defer func() {
		gdi32.NewProc("BitBlt").Call(screen, 0, 0, uintptr(r.Right), uintptr(r.Bottom), mem, 0, 0, 0x00CC0020)
		pSelectObject.Call(mem, old)
		pDeleteObject.Call(bmp)
		gdi32.NewProc("DeleteDC").Call(mem)
	}()
	hdc = mem
	pFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), a.brBg)

	// text box frames
	focus := focused()
	for _, f := range []struct {
		r RECT
		h uintptr
	}{{a.urlRect, a.urlEdit}, {a.searchRect, a.search}} {
		edge := pal.border
		if focus == f.h {
			edge = pal.accent
		}
		roundRect(hdc, f.r, pal.list, edge, 8)
	}

	// banners
	if a.snap != nil {
		if a.credsRect.Right > 0 {
			a.paintBanner(hdc, a.credsRect, pal.warn, "Downloads can't start yet. Add your User-Agent and Cookie in Settings.")
		}
		if a.recRect.Right > 0 {
			a.paintBanner(hdc, a.recRect, pal.err, a.snap.Recovery)
		}
	}

	// toolbar hairlines
	for _, x := range a.seps {
		if br := windowRect(a.list); br.Bottom > 0 {
			var lp POINT
			lp.Y = 0
		}
		y := a.toolY()
		fill(hdc, RECT{x, y + sc(6), x + 1, y + sc(toolH) - sc(6)}, pal.border)
	}
	// the line over the table
	lt := a.toolY() + sc(toolH) + sc(10)
	fill(hdc, RECT{0, lt, r.Right, lt + 1}, pal.border)

	a.paintStatus(hdc)
}

func (a *App) toolY() int32 {
	y := sc(margin) + sc(topH) + sc(12)
	for _, b := range []RECT{a.credsRect, a.recRect} {
		if b.Right > 0 {
			y += sc(bannerH) + sc(8)
		}
	}
	return y
}

func (a *App) paintBanner(hdc uintptr, r RECT, tone uint32, text string) {
	roundRect(hdc, r, pal.raised, pal.border, 8)
	ir := RECT{r.Left + sc(12), r.Top, r.Left + sc(32), r.Bottom}
	drawText(hdc, icoWarn, ir, tone, a.f.icon, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	tr := RECT{r.Left + sc(40), r.Top, r.Right - sc(140), r.Bottom}
	drawText(hdc, text, tr, pal.text, a.f.ui, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

// paintStatus: the counts with their dots, the latest notice, the total speed and the version
func (a *App) paintStatus(hdc uintptr) {
	r := a.statusRect
	fill(hdc, RECT{r.Left, r.Top, r.Right, r.Top + 1}, pal.border)
	if a.snap == nil {
		return
	}
	t := a.snap.Totals
	x := sc(margin)
	cy := (r.Top + r.Bottom) / 2
	for _, c := range []struct {
		n     int
		label string
		color uint32
		show  bool
	}{
		{t.Downloading, "downloading", pal.accent, true}, {t.Queued, "waiting", pal.text2, true}, {t.Paused, "paused", pal.muted, true},
		{t.Complete, "finished", pal.ok, true}, {t.Error, "failed", pal.err, t.Error > 0},
	} {
		if !c.show {
			continue
		}
		fillCircle(hdc, float32(x+sc(4)), float32(cy), float32(sc(4)), c.color)
		s := fmt.Sprintf("%d %s", c.n, c.label)
		tw := textWidth(hdc, s, a.f.small)
		drawText(hdc, s, RECT{x + sc(12), r.Top, x + sc(12) + tw + 2, r.Bottom}, pal.text2, a.f.small, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
		x += sc(12) + tw + sc(16)
	}
	right := r.Right - sc(margin)
	ver := ""
	if a.snap.App != "" {
		ver = "v" + strings.TrimPrefix(a.snap.App, "v")
	}
	if ver != "" {
		vw := textWidth(hdc, ver, a.f.small)
		drawText(hdc, ver, RECT{right - vw, r.Top, right, r.Bottom}, pal.muted, a.f.small, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
		right -= vw + sc(16)
	}
	speed := orStr(fmtSpeed(t.Speed), "0 B/s")
	sw := textWidth(hdc, speed, a.f.num)
	drawText(hdc, speed, RECT{right - sw, r.Top, right, r.Bottom}, pal.text, a.f.num, DT_RIGHT|DT_VCENTER|DT_SINGLELINE)
	right -= sw + sc(24)
	a.noticeRect = RECT{x + sc(8), r.Top, right, r.Bottom}
	if a.note.text != "" {
		c := pal.text2
		switch a.note.level {
		case "ok":
			c = pal.ok
		case "cookie":
			c = pal.accent
		case "warn":
			c = pal.warn
		case "error":
			c = pal.err
		}
		drawText(hdc, strings.ReplaceAll(a.note.text, "\n", " · "), a.noticeRect, c, a.f.small, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
}

func (a *App) invalidateStatus() {
	r := a.statusRect
	pInvalidateRect.Call(a.hwnd, uintptr(unsafe.Pointer(&r)), 0)
}

// toast shows a message in the status bar for a while (errors and warnings longer)
func (a *App) toast(text, level string) {
	if text == "" {
		return
	}
	d := 5 * time.Second
	switch level {
	case "error", "cookie":
		d = 10 * time.Second
	case "warn":
		d = 12 * time.Second
	}
	a.note = notice{text: text, level: level, until: time.Now().Add(d)}
	a.invalidateStatus()
}

// ---------------- the window procedure ----------------

func (a *App) mainProc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case WM_SIZE:
		if a.dlg != nil && a.dlg.o.inWindow { // the greyed snapshot no longer fits: cancel the question
			a.dlg.finish(false)
		}
		if wp == SIZE_MINIMIZED {
			if a.snap != nil && a.mgr.Settings().MinimizeToTray {
				a.toTray()
			}
			return 0
		}
		if a.list != 0 {
			a.layout()
		}
		return 0
	case WM_GETMINMAXINFO:
		mm := (*MINMAXINFO)(unsafe.Pointer(lp))
		mm.MinTrackSize = POINT{sc(1080), sc(480)}
		return 0
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := pBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		a.paintMain(hdc)
		pEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_CTLCOLOREDIT:
		pSetTextColor.Call(wp, uintptr(pal.text))
		pSetBkColor.Call(wp, uintptr(pal.list))
		return a.brList
	case WM_CTLCOLORSTATIC, WM_CTLCOLORBTN:
		pSetTextColor.Call(wp, uintptr(pal.text2))
		pSetBkColor.Call(wp, uintptr(pal.bg))
		return a.brBg
	case WM_DRAWITEM:
		a.drawButton((*DRAWITEMSTRUCT)(unsafe.Pointer(lp)))
		return 1
	case WM_NOTIFY:
		return a.onNotify((*NMHDR)(unsafe.Pointer(lp)), lp)
	case WM_COMMAND:
		id, code := wp&0xFFFF, wp>>16
		switch {
		case lp == a.urlEdit || lp == a.search:
			if code == EN_CHANGE && lp == a.search {
				a.searchText = strings.ToLower(strings.TrimSpace(getText(a.search)))
				a.rebuild()
			}
			if code == 0x100 || code == 0x200 { // EN_SETFOCUS, EN_KILLFOCUS: the frame shows focus
				pInvalidateRect.Call(a.hwnd, 0, 0)
			}
		case id == IDCANCEL && focused() == a.list:
			a.sel = map[int64]bool{}
			a.syncSelection()
		case code == BN_CLICKED || code == BN_DOUBLECLICKED:
			a.onButton(lp)
		}
		return 0
	case WM_TIMER:
		a.tick()
		return 0
	case WM_SETTINGCHANGE:
		// Windows (10 above all) sends ImmersiveColorSet for much more than dark/light: power, accent colour,
		// display changes. Repainting every control each time made the window flicker, so only a real switch counts.
		if lp != 0 && syscall.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(lp)), 64)) == "ImmersiveColorSet" &&
			a.themeName == "system" && systemDark() != pal.dark {
			a.applyTheme()
		}
	case WM_SETFOCUS:
		pSetFocus.Call(a.list)
		return 0
	case msgRun:
		a.mu.Lock()
		q := a.queue
		a.queue = nil
		a.mu.Unlock()
		for _, f := range q {
			f()
		}
		return 0
	case msgSel:
		a.onSelection()
		return 0
	case msgCols:
		a.saveColumns()
		return 0
	case msgTray:
		switch lp & 0xFFFF {
		case WM_LBUTTONUP, WM_LBUTTONDBLCLK:
			a.fromTray()
		case WM_RBUTTONUP:
			a.trayMenu()
		}
		return 0
	case msgShow:
		a.fromTray()
		return 0
	case WM_CLOSE:
		if a.mgr.Settings().CloseToTray && !a.quitting {
			a.toTray()
			return 0
		}
		a.shutDown()
		return 0
	case WM_DESTROY:
		a.removeTrayIcon()
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, uintptr(msg), wp, lp)
	return r
}

// cueSubclass draws the link box's hint while it is empty (a multi-line box has no built-in one)
func (a *App) cueSubclass(h, msg, wp, lp, id, ref uintptr) uintptr {
	// While the box is empty it is painted here, background and hint in one go: letting the box paint itself first and
	// drawing the hint over it afterwards showed the empty box for a moment on every repaint (a flicker)
	if (msg == WM_PAINT || msg == WM_ERASEBKGND) && getText(h) == "" {
		if msg == WM_ERASEBKGND {
			return 1
		}
		user32.NewProc("HideCaret").Call(h)
		var ps PAINTSTRUCT
		hdc, _, _ := pBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		cr := clientRect(h)
		pFillRect.Call(hdc, uintptr(unsafe.Pointer(&cr)), a.brList)
		cr.Left += sc(2)
		cr.Top += sc(1)
		drawText(hdc, "Paste links, one per line, then press Add to list. To download part of a video, give its start, end and length:\n"+
			`["https://…/video/1234567/play","55:00","1:10:00","1:30:00"]`, cr, pal.muted, a.f.ui, DT_LEFT|DT_WORDBREAK)
		pEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		user32.NewProc("ShowCaret").Call(h)
		return 0
	}
	r, _, _ := pDefSubclassProc.Call(h, msg, wp, lp)
	if msg == WM_CHAR || msg == WM_KEYDOWN || msg == WM_SETFOCUS || msg == WM_KILLFOCUS {
		pInvalidateRect.Call(h, 0, 1)
	}
	return r
}

// runOnUI queues f to run on the window thread (background work calls this)
func (a *App) runOnUI(f func()) {
	a.mu.Lock()
	a.queue = append(a.queue, f)
	a.mu.Unlock()
	post(a.hwnd, msgRun, 0, 0)
}

// ---------------- live updates ----------------

func (a *App) tick() {
	if a.dlg != nil && a.dlg.o.inWindow {
		return // the controls under the in-window question would repaint over it; catch up once it closes
	}
	if v := a.mgr.Version(); v != a.ver {
		a.apply(a.mgr.Snapshot())
	}
	if a.note.text != "" && time.Now().After(a.note.until) {
		a.note = notice{}
		a.invalidateStatus()
	}
}

func (a *App) refresh() { a.apply(a.mgr.Snapshot()) }

func (a *App) apply(s manager.Snapshot) {
	old := a.snap
	a.snap, a.ver = &s, s.Version
	a.rebuild()
	for _, it := range s.Items {
		if _, ok := a.serverIndex[it.Server]; !ok && it.Server != "" {
			a.serverIndex[it.Server] = len(a.serverIndex)
		}
	}
	// the category button: the chosen one may have been removed
	found := a.addCat == ""
	for _, c := range s.Categories {
		found = found || c.ID == a.addCat
	}
	if !found {
		a.addCat = ""
	}
	a.paintCategory()
	if old == nil || old.Mode != s.Mode {
		for _, b := range a.modeBtns {
			pInvalidateRect.Call(b, 0, 0)
		}
	}
	if old == nil || old.GroupSplit != s.GroupSplit || old.NeedCreds != s.NeedCreds || old.Recovery != s.Recovery {
		showIf(a.btnExpand, s.GroupSplit)
		a.layout()
	}
	a.showNotices(s.Notices)
	a.takeListened(s.Listener)
	if a.sw != nil {
		a.sw.syncServerList(s.ServerList)
	}
	if old == nil || old.AutoCookie != s.AutoCookie {
		t := "Auto Import Cookies from Clipboard is off. Click to switch it on."
		if s.AutoCookie {
			t = "Auto Import Cookies from Clipboard is on: a copy that starts with a cookie keyword (Settings, Connection) replaces the saved cookie at once. Click to switch it off."
		}
		a.setTip(a.btnAutoCookie, t)
		pInvalidateRect.Call(a.btnAutoCookie, 0, 0)
	}
	if old == nil || old.Listener.Enabled != s.Listener.Enabled || old.Listener.Added != s.Listener.Added || old.Listener.Error != s.Listener.Error {
		t := "Link listener is off. Click to switch it on."
		if s.Listener.Enabled {
			t = "Link listener is on: links you copy are added to the link box. Click to switch it off."
			if s.Listener.Added > 0 {
				t += fmt.Sprintf(" Added %d so far.", s.Listener.Added)
			}
			if s.Listener.Error != "" {
				t += " Problem: " + s.Listener.Error
			}
		}
		a.setTip(a.btnListen, t)
		pInvalidateRect.Call(a.btnListen, 0, 0)
	}
	if s.Theme != a.themeName {
		a.themeName = s.Theme
		a.applyTheme()
	}
	a.applyColumns(s.Columns)
	a.invalidateStatus()
}

func (a *App) paintCategory() {
	name := "No category"
	for _, c := range a.snap.Categories {
		if c.ID == a.addCat {
			name = c.Name
		}
	}
	if b := a.buttons[a.btnCat]; b.label != name {
		b.label = name
		pInvalidateRect.Call(a.btnCat, 0, 0)
	}
}

// showNotices puts the manager's new messages in the status bar; the first snapshot only notes where they are
func (a *App) showNotices(list []manager.Notice) {
	if len(list) == 0 {
		return
	}
	last := list[len(list)-1].ID
	if a.lastNotice == 0 && a.ver != 0 && !a.linksSeen {
		a.lastNotice = last
		return
	}
	for _, n := range list {
		if n.ID <= a.lastNotice {
			continue
		}
		level := n.Level
		if level != "error" && (strings.HasPrefix(n.Text, "Completed") || strings.HasPrefix(n.Text, "Saved")) {
			level = "ok"
		}
		a.toast(n.Text, level)
		a.lastNotice = n.ID
		if n.Level == "cookie" && a.sw != nil {
			a.sw.takeCookie()
		}
	}
}

// takeListened puts the links the listener found under the last line of the link box. The first snapshot only
// notes where the list is, so old links are not added again.
func (a *App) takeListened(l manager.ListenerView) {
	top := int64(0)
	if len(l.Links) > 0 {
		top = l.Links[len(l.Links)-1].ID
	}
	if !a.linksSeen {
		a.linksSeen, a.lastLink = true, top
		return
	}
	var fresh []string
	for _, x := range l.Links {
		if x.ID > a.lastLink {
			fresh = append(fresh, x.Line)
		}
	}
	if top > a.lastLink {
		a.lastLink = top
	}
	if len(fresh) == 0 {
		return
	}
	if box, ok := mergeListened(getText(a.urlEdit), fresh); ok {
		setText(a.urlEdit, strings.ReplaceAll(box, "\n", "\r\n"))
		send(a.urlEdit, EM_SETSEL, ^uintptr(0)>>1, ^uintptr(0)>>1)
		send(a.urlEdit, EM_SCROLLCARET, 0, 0)
	}
}

// ---------------- buttons ----------------

func (a *App) onButton(h uintptr) {
	switch h {
	case a.btnAdd:
		a.addLinks()
		return
	case a.btnCat:
		a.categoryMenu()
		return
	case a.btnListen:
		on := a.snap != nil && a.snap.Listener.Enabled
		if err := a.mgr.SetListenEnabled(!on); err != nil {
			a.toast("Link listener: "+err.Error(), "error")
			if !on && strings.Contains(strings.ToLower(err.Error()), "text file") {
				a.openSettings(pageListener)
			}
		}
		a.refresh()
		return
	case a.btnAutoCookie:
		s := a.mgr.Settings()
		s.AutoCookie = !s.AutoCookie
		if err := a.mgr.SetSettings(s); err != nil {
			a.toast("Auto Import Cookies: "+err.Error(), "error")
		}
		a.refresh()
		return
	case a.btnCookie:
		a.replaceCookieFromClipboard(a.hwnd, nil)
		return
	case a.btnSettings:
		a.openSettings(-1)
		return
	case a.btnCreds:
		a.openSettings(pageConnection)
		return
	case a.btnRecovery:
		a.mgr.DismissRecovery()
		a.refresh()
		return
	case a.btnQuit:
		a.shutDown()
		return
	}
	for i, b := range a.modeBtns {
		if h == b {
			mode := []string{"normal", "hybrid", "series"}[i]
			if err := a.mgr.SetMode(mode); err != nil {
				a.toast(err.Error(), "error")
			}
			a.refresh()
			return
		}
	}
	for _, t := range a.tools {
		if t.h != h {
			continue
		}
		ids := a.selectedIDs()
		if t.needsSel && len(ids) == 0 {
			a.toast("Select one or more rows first.", "info")
			return
		}
		switch t.action {
		case "top", "up", "down", "bottom":
			a.moveRows(t.action)
		case "remove":
			a.removeRows(ids)
		case "expand":
			a.expandAll()
		case "opendone":
			a.openDone(-1)
		default:
			if !t.needsSel {
				ids = nil
			}
			a.act(t.action, ids, "")
		}
		return
	}
}

func (a *App) categoryMenu() {
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)
	item := func(id int, label string, on bool) {
		f := uintptr(MF_STRING)
		if on {
			f |= MF_CHECKED
		}
		pAppendMenu.Call(m, f, uintptr(id), uintptr(unsafe.Pointer(u16(label))))
	}
	item(1, "No category", a.addCat == "")
	for i, c := range a.snap.Categories {
		item(10+i, c.Name, c.ID == a.addCat)
	}
	pAppendMenu.Call(m, MF_SEPARATOR, 0, 0)
	item(2, "Edit categories…", false)
	r := windowRect(a.btnCat)
	cmd, _, _ := pTrackPopupMenu.Call(m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(r.Left), uintptr(r.Bottom+sc(2)), 0, a.hwnd, 0)
	switch {
	case cmd == 1:
		a.addCat = ""
	case cmd == 2:
		a.openSettings(pageCategories)
	case cmd >= 10 && int(cmd)-10 < len(a.snap.Categories):
		a.addCat = a.snap.Categories[cmd-10].ID
	}
	a.paintCategory()
}

func (a *App) addLinks() {
	text := strings.ReplaceAll(getText(a.urlEdit), "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		a.toast("Paste one or more links first.", "warn")
		pSetFocus.Call(a.urlEdit)
		return
	}
	added, problems := a.mgr.AddTo(text, a.addCat)
	if added > 0 {
		a.toast("Added "+plural(added, "row", "rows")+".", "ok")
	}
	allDup := true
	for _, p := range problems {
		allDup = allDup && strings.HasPrefix(p, "already in the list")
	}
	if len(problems) == 0 || allDup {
		setText(a.urlEdit, "")
	} else if kept, ok := keepBadLines(text, problems); ok {
		setText(a.urlEdit, strings.ReplaceAll(kept, "\n", "\r\n"))
	}
	if len(problems) > 0 {
		shown := problems
		more := ""
		if len(shown) > 4 {
			more = fmt.Sprintf("\n…and %d more", len(shown)-4)
			shown = shown[:4]
		}
		msg := strings.Join(shown, "\n") + more
		if added > 0 {
			a.toast(msg, "warn")
		} else {
			a.ask(a.hwnd, askOpts{title: "Nothing was added", text: msg, ok: "OK", okOnly: true})
		}
	}
	a.refresh()
}

// act runs one table action and shows what it says
func (a *App) act(action string, ids []int64, extra string) {
	m := a.mgr
	msg := ""
	var err error
	switch action {
	case "start":
		m.Start(ids)
	case "pause":
		m.Pause(ids)
	case "forcestart":
		if n := m.ForceStart(ids); n > 0 {
			msg = plural(n, "inactive row was", "inactive rows were") + " not started. Set them to active first."
		}
	case "forcestartall":
		if n := m.ForceStartAll(); n > 0 {
			msg = plural(n, "inactive row was", "inactive rows were") + " not started. Set them to active first."
		}
	case "startall":
		m.StartAll()
	case "pauseall":
		m.PauseAll()
	case "top", "up", "down", "bottom":
		m.Move(ids, action)
	case "arrangetop", "arrangebottom":
		m.Arrange(ids, action == "arrangebottom")
	case "remove":
		m.Remove(ids, false)
	case "removefiles":
		m.Remove(ids, true)
	case "clearcompleted":
		m.ClearCompleted()
	case "m3u8":
		m.SaveM3U8(ids)
		msg = "Getting the playlist…"
	case "setcategory":
		var n int
		if n, err = m.SetCategory(ids, extra); err == nil && n > 0 {
			msg = "Changed the category of " + plural(n, "row", "rows") + ". They start again in the new folders."
		}
	case "resetserver":
		if n := m.ResetServer(ids); n < len(ids) {
			msg = plural(len(ids)-n, "row was", "rows were") + " not reset: downloading or finished."
		}
	case "changeserver":
		var n int
		if n, err = m.ChangeServer(ids, extra); err == nil {
			msg = "Changing the server of " + plural(n, "row", "rows") + "…"
			if n < len(ids) {
				msg += " " + plural(len(ids)-n, "row was", "rows were") + " left alone: downloading, finished or without a playlist yet."
			}
		}
	case "uniqueservers":
		msg = "Looking for repeating servers…"
		if !m.ResetRepeatingServers() {
			msg = "Unique servers is already running."
		}
	case "activate":
		m.SetActive(ids, true)
	case "deactivate":
		m.SetActive(ids, false)
	}
	if err != nil {
		a.toast(err.Error(), "error")
	} else if msg != "" {
		level := "info"
		if strings.Contains(msg, "not started") {
			level = "warn"
		}
		a.toast(msg, level)
	}
	a.refresh()
}

func (a *App) openDone(id int64) {
	var dir string
	var err error
	if id >= 0 {
		dir, err = a.mgr.DirFor(id, "done")
	} else {
		dir, err = a.mgr.RedirectDir()
	}
	if err == nil {
		err = a.o.OpenFolder(dir)
	}
	if err != nil {
		a.toast(err.Error(), "error")
	}
}

// replaceCookieFromClipboard asks, then saves the copied text as the cookie (main window and Settings)
func (a *App) replaceCookieFromClipboard(owner uintptr, after func()) {
	text, err := a.o.ReadClipboard()
	text = strings.TrimSpace(text)
	if text == "" {
		why := "The clipboard has no text."
		if err != nil {
			why = err.Error() + "."
		}
		a.toast("Nothing to replace the cookie with. "+why+" Copy the cookie first, then press Replace cookie again.", "warn")
		return
	}
	cookie := strings.Join(strings.Fields(strings.ReplaceAll(text, "\r\n", " ")), " ")
	if !a.ask(owner, askOpts{title: "Replace the cookie?", ok: "Replace cookie",
		text: fmt.Sprintf("The saved cookie will be replaced with the new one (%d characters). Downloads keep going and use it from their next request.", len(cookie))}).ok {
		return
	}
	if err := a.mgr.SetCookie(cookie); err != nil {
		a.toast("Replace cookie: "+err.Error(), "error")
		return
	}
	a.toast(fmt.Sprintf("Cookie replaced (%d characters).", len(cookie)), "ok")
	if after != nil {
		after()
	}
	a.refresh()
}

// ---------------- closing, the tray ----------------

// shutDown closes the program, asking first while downloads are running or waiting (they continue next time)
func (a *App) shutDown() {
	if t := a.snap.Totals; t.Downloading+t.Queued > 0 && !a.ask(a.hwnd, askOpts{title: "Shut down Recurbate?", ok: "Shut down",
		text: "Downloads that are running or waiting are paused and saved. They continue the next time you start Recurbate."}).ok {
		return
	}
	a.quit()
}

// confirmQuit is Ctrl+Q: it asks inside the main window, over the greyed-out window, then quits
func (a *App) confirmQuit() {
	if a.inTray {
		a.fromTray()
	} else if r, _, _ := pIsIconic.Call(a.hwnd); r != 0 {
		show(a.hwnd, SW_RESTORE)
	}
	pSetForeground.Call(a.hwnd)
	if a.ask(a.hwnd, askOpts{title: "Quit Recurbate?", ok: "Quit", inWindow: true,
		text: "Recurbate closes fully, not to the tray. Downloads that are running or waiting are paused and saved, and continue the next time you start it."}).ok {
		a.quit()
	}
}

// quit closes every window without asking (after Ctrl+Q's question, the tray's Exit)
func (a *App) quit() {
	a.quitting = true
	if a.dlg != nil {
		a.dlg.finish(false)
	}
	if a.sw != nil {
		pDestroyWindow.Call(a.sw.hwnd)
		a.sw = nil
	}
	pDestroyWindow.Call(a.hwnd)
}

func (a *App) trayData() *NOTIFYICONDATA {
	d := &NOTIFYICONDATA{Hwnd: a.hwnd, ID: 1, Flags: NIF_MESSAGE | NIF_ICON | NIF_TIP, CallbackMessage: msgTray, Icon: a.iconSm}
	d.Size = uint32(unsafe.Sizeof(*d))
	copy(d.Tip[:], syscall.StringToUTF16("Recurbate"))
	return d
}

func (a *App) toTray() {
	if !a.inTray {
		pShellNotifyIcon.Call(NIM_ADD, uintptr(unsafe.Pointer(a.trayData())))
		a.inTray = true
	}
	show(a.hwnd, SW_HIDE)
	if a.sw != nil {
		show(a.sw.hwnd, SW_HIDE)
	}
}

func (a *App) fromTray() {
	a.removeTrayIcon()
	if r, _, _ := pIsIconic.Call(a.hwnd); r != 0 {
		show(a.hwnd, SW_RESTORE)
	} else {
		show(a.hwnd, SW_SHOW)
	}
	if a.sw != nil {
		show(a.sw.hwnd, SW_SHOW)
	}
	pSetForeground.Call(a.hwnd)
}

func (a *App) removeTrayIcon() {
	if a.inTray {
		pShellNotifyIcon.Call(NIM_DELETE, uintptr(unsafe.Pointer(a.trayData())))
		a.inTray = false
	}
}

func (a *App) trayMenu() {
	m, _, _ := pCreatePopupMenu.Call()
	pAppendMenu.Call(m, 0, 1, uintptr(unsafe.Pointer(u16("Show"))))
	pAppendMenu.Call(m, 0, 2, uintptr(unsafe.Pointer(u16("Exit"))))
	pt := cursorPos()
	pSetForeground.Call(a.hwnd) // so the menu closes when clicking elsewhere
	cmd, _, _ := pTrackPopupMenu.Call(m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, a.hwnd, 0)
	pDestroyMenu.Call(m)
	switch cmd {
	case 1:
		a.fromTray()
	case 2:
		a.quit()
	}
}

// ---------------- drawing the buttons ----------------

// btnSubclass gives every owner-drawn button its hover state
func (a *App) btnSubclass(h, msg, wp, lp, id, ref uintptr) uintptr {
	switch msg {
	case WM_ERASEBKGND:
		return 1 // drawButton covers the whole button; an erase first would flash its background
	case WM_MOUSEMOVE:
		if a.hot != h {
			old := a.hot
			a.hot = h
			pInvalidateRect.Call(old, 0, 0)
			pInvalidateRect.Call(h, 0, 0)
			trackLeave(h)
		}
	case WM_MOUSELEAVE:
		if a.hot == h {
			a.hot = 0
			pInvalidateRect.Call(h, 0, 0)
		}
	}
	r, _, _ := pDefSubclassProc.Call(h, uintptr(msg), wp, lp)
	return r
}

func (a *App) drawButton(d *DRAWITEMSTRUCT) {
	if d.CtlType == ODT_LISTBOX {
		if a.sw != nil {
			a.sw.drawListItem(d)
		}
		return
	}
	b := a.buttons[d.HwndItem]
	if b == nil {
		return
	}
	r := d.Rc
	// draw into a bitmap first and copy it in one go: drawn straight on screen, a repaint (hover, a refresh) could
	// show the bare background for a moment
	mem, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(d.Hdc)
	bmp, _, _ := gdi32.NewProc("CreateCompatibleBitmap").Call(d.Hdc, uintptr(r.Right), uintptr(r.Bottom))
	oldBmp, _, _ := pSelectObject.Call(mem, bmp)
	defer func() {
		gdi32.NewProc("BitBlt").Call(d.Hdc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), mem, uintptr(r.Left), uintptr(r.Top), 0x00CC0020) // SRCCOPY
		pSelectObject.Call(mem, oldBmp)
		pDeleteObject.Call(bmp)
		gdi32.NewProc("DeleteDC").Call(mem)
	}()
	hdc := mem
	pressed := d.ItemState&ODS_SELECTED != 0
	focus := d.ItemState&ODS_FOCUS != 0 && d.ItemState&ODS_NOFOCUS == 0 // only after keyboard use
	hot := d.HwndItem == a.hot
	on := b.on != nil && b.on()
	dim := b.dim != nil && b.dim()
	back := pal.bg
	if b.banner {
		back = pal.raised
	}
	fill(hdc, r, back)
	fg := pal.text
	if dim {
		fg = pal.muted
	}
	switch b.kind {
	case kindTool, kindIcon:
		switch {
		case pressed || on:
			roundRect(hdc, r, pal.pressed, pal.pressed, 6)
		case hot:
			roundRect(hdc, r, pal.hover, pal.hover, 6)
		}
		if focus {
			roundRect(hdc, r, 0, pal.accent, 6)
			inner := RECT{r.Left + 1, r.Top + 1, r.Right - 1, r.Bottom - 1}
			if !(pressed || on || hot) {
				fill(hdc, RECT{}, 0)
				roundRect(hdc, inner, pal.bg, pal.bg, 5)
			}
		}
		if on && b.kind == kindIcon {
			fg = pal.accent
		}
		if b.kind == kindIcon {
			drawText(hdc, b.icon, r, fg, a.f.icon, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
			return
		}
		ir := RECT{r.Left + sc(10), r.Top, r.Left + sc(26), r.Bottom}
		drawText(hdc, b.icon, ir, fg, a.f.icon, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
		tr := RECT{r.Left + sc(32), r.Top, r.Right - sc(6), r.Bottom}
		drawText(hdc, b.label, tr, fg, a.f.ui, DT_LEFT|DT_VCENTER|DT_SINGLELINE)
	case kindPrimary, kindButton:
		face, edge, tc := pal.raised, pal.border, pal.text
		if b.kind == kindPrimary {
			face, edge, tc = pal.primary, pal.primary, pal.onPrim
		}
		if b.danger {
			face, edge, tc = pal.err, pal.err, hexColor("FFFFFF")
		}
		switch {
		case pressed:
			if b.kind == kindButton && !b.danger {
				face = pal.pressed
			}
		case hot:
			if b.kind == kindButton && !b.danger {
				face = pal.lift
			}
		}
		if b.banner && b.kind == kindButton { // one step lighter than the banner it sits on
			face = pal.lift
			if hot || pressed {
				face = pal.pressed
			}
		}
		if focus {
			edge = pal.accent
		}
		roundRect(hdc, r, face, edge, 8)
		if (hot || pressed) && b.kind != kindButton || b.danger && (hot || pressed) {
			// a filled button shows hover as a hairline inset, so its colour stays honest
			in := RECT{r.Left + sc(2), r.Top + sc(2), r.Right - sc(2), r.Bottom - sc(2)}
			roundRect(hdc, in, face, face, 6)
		}
		drawText(hdc, b.label, r, tc, a.f.strong, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	case kindSegment:
		// one part of a joined choice: the shape runs past the inner edges (clipped there), so only the outer corners round
		shape := r
		if b.seg > 0 {
			shape.Left -= sc(12)
		}
		if b.seg < 2 {
			shape.Right += sc(12)
		}
		edge := pal.border
		if focus {
			edge = pal.accent
		}
		roundRect(hdc, shape, pal.raised, edge, 8)
		if b.seg > 0 {
			fill(hdc, RECT{r.Left, r.Top + sc(8), r.Left + 1, r.Bottom - sc(8)}, pal.border)
		}
		tc, font := pal.text2, a.f.ui
		inner := RECT{r.Left + sc(3), r.Top + sc(3), r.Right - sc(3), r.Bottom - sc(3)}
		switch {
		case on || pressed:
			roundRect(hdc, inner, pal.list, pal.list, 6)
			tc, font = pal.text, a.f.strong
		case hot:
			tc = pal.text
		}
		drawText(hdc, b.label, r, tc, font, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	case kindDrop:
		edge := pal.border
		if focus || hot {
			edge = pal.text2
		}
		roundRect(hdc, r, pal.list, edge, 8)
		tr := RECT{r.Left + sc(12), r.Top, r.Right - sc(30), r.Bottom}
		drawText(hdc, b.label, tr, pal.text, a.f.ui, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
		ir := RECT{r.Right - sc(28), r.Top, r.Right - sc(10), r.Bottom}
		drawText(hdc, icoChevron, ir, pal.text2, a.f.iconSmall, DT_CENTER|DT_VCENTER|DT_SINGLELINE)
	case kindCheck:
		bg := pal.bg
		fill(hdc, r, bg)
		box := RECT{r.Left, r.Top + sc(4), r.Left + sc(18), r.Top + sc(22)}
		drawCheck(hdc, box, on, false, hot || focus)
		tr := RECT{r.Left + sc(28), r.Top + sc(3), r.Right, r.Bottom}
		drawText(hdc, b.label, tr, fg, a.f.ui, DT_LEFT|DT_WORDBREAK)
	case kindNav:
		tc := pal.text2
		switch {
		case on || pressed:
			roundRect(hdc, r, pal.raised, pal.raised, 6)
			spine := RECT{r.Left, r.Top + sc(8), r.Left + sc(3), r.Bottom - sc(8)}
			roundRect(hdc, spine, pal.accent, pal.accent, 1)
			tc = pal.text
		case hot:
			roundRect(hdc, r, pal.hover, pal.hover, 6)
			tc = pal.text
		}
		if focus {
			roundRect(hdc, r, 0, pal.accent, 6)
			in := RECT{r.Left + 1, r.Top + 1, r.Right - 1, r.Bottom - 1}
			face := pal.bg
			if on {
				face = pal.raised
			}
			roundRect(hdc, in, face, face, 5)
		}
		tr := RECT{r.Left + sc(14), r.Top, r.Right - sc(8), r.Bottom}
		drawText(hdc, b.label, tr, tc, a.f.ui, DT_LEFT|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	}
}
