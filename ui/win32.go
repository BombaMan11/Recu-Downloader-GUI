//go:build windows

package ui

// The Windows API calls the native window uses, called straight through syscall (no extra modules).
// Adapted from Video Lister's win32.go.

import (
	"math"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	comctl32 = syscall.NewLazyDLL("comctl32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	uxtheme  = syscall.NewLazyDLL("uxtheme.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")

	pRegisterClassEx     = user32.NewProc("RegisterClassExW")
	pCreateWindowEx      = user32.NewProc("CreateWindowExW")
	pDefWindowProc       = user32.NewProc("DefWindowProcW")
	pGetMessage          = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessage     = user32.NewProc("DispatchMessageW")
	pIsDialogMessage     = user32.NewProc("IsDialogMessageW")
	pPostMessage         = user32.NewProc("PostMessageW")
	pSendMessage         = user32.NewProc("SendMessageW")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pShowWindow          = user32.NewProc("ShowWindow")
	pMoveWindow          = user32.NewProc("MoveWindow")
	pSetWindowPos        = user32.NewProc("SetWindowPos")
	pSetWindowText       = user32.NewProc("SetWindowTextW")
	pGetWindowTextLength = user32.NewProc("GetWindowTextLengthW")
	pGetWindowText       = user32.NewProc("GetWindowTextW")
	pGetClientRect       = user32.NewProc("GetClientRect")
	pGetWindowRect       = user32.NewProc("GetWindowRect")
	pAdjustWindowRectEx  = user32.NewProc("AdjustWindowRectEx")
	pDestroyWindow       = user32.NewProc("DestroyWindow")
	pLoadCursor          = user32.NewProc("LoadCursorW")
	pLoadImage           = user32.NewProc("LoadImageW")
	pGetDpiForSystem     = user32.NewProc("GetDpiForSystem")
	pSetProcessDPIAware  = user32.NewProc("SetProcessDPIAware")
	pInvalidateRect      = user32.NewProc("InvalidateRect")
	pRedrawWindow        = user32.NewProc("RedrawWindow")
	pFillRect            = user32.NewProc("FillRect")
	pDrawText            = user32.NewProc("DrawTextW")
	pOpenClipboard       = user32.NewProc("OpenClipboard")
	pEmptyClipboard      = user32.NewProc("EmptyClipboard")
	pSetClipboardData    = user32.NewProc("SetClipboardData")
	pCloseClipboard      = user32.NewProc("CloseClipboard")
	pSetTimer            = user32.NewProc("SetTimer")
	pKillTimer           = user32.NewProc("KillTimer")
	pSetForeground       = user32.NewProc("SetForegroundWindow")
	pIsIconic            = user32.NewProc("IsIconic")
	pIsWindow            = user32.NewProc("IsWindow")
	pIsWindowVisible     = user32.NewProc("IsWindowVisible")
	pCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	pAppendMenu          = user32.NewProc("AppendMenuW")
	pTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	pDestroyMenu         = user32.NewProc("DestroyMenu")
	pGetCursorPos        = user32.NewProc("GetCursorPos")
	pGetKeyState         = user32.NewProc("GetKeyState")
	pSetFocus            = user32.NewProc("SetFocus")
	pGetFocus            = user32.NewProc("GetFocus")
	pEnableWindow        = user32.NewProc("EnableWindow")
	pGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	pScreenToClient      = user32.NewProc("ScreenToClient")
	pClientToScreen      = user32.NewProc("ClientToScreen")
	pTrackMouseEvent     = user32.NewProc("TrackMouseEvent")
	pBeginPaint          = user32.NewProc("BeginPaint")
	pEndPaint            = user32.NewProc("EndPaint")
	pFindWindowEx        = user32.NewProc("FindWindowExW")
	pGetWindowThreadPID  = user32.NewProc("GetWindowThreadProcessId")
	pGetParent           = user32.NewProc("GetParent")

	pCreateFont       = gdi32.NewProc("CreateFontW")
	pCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	pDeleteObject     = gdi32.NewProc("DeleteObject")
	pSelectObject     = gdi32.NewProc("SelectObject")
	pSetTextColor     = gdi32.NewProc("SetTextColor")
	pSetBkColor       = gdi32.NewProc("SetBkColor")
	pSetBkMode        = gdi32.NewProc("SetBkMode")

	pGetModuleHandle = kernel32.NewProc("GetModuleHandleW")
	pGlobalAlloc     = kernel32.NewProc("GlobalAlloc")
	pGlobalLock      = kernel32.NewProc("GlobalLock")
	pGlobalUnlock    = kernel32.NewProc("GlobalUnlock")
	pGlobalFree      = kernel32.NewProc("GlobalFree")
	pCreateMutex     = kernel32.NewProc("CreateMutexW")
	pGetProcAddress  = kernel32.NewProc("GetProcAddress")
	pOpenProcess     = kernel32.NewProc("OpenProcess")
	pQueryImageName  = kernel32.NewProc("QueryFullProcessImageNameW")
	pCloseHandle     = kernel32.NewProc("CloseHandle")

	pInitCommonControlsEx = comctl32.NewProc("InitCommonControlsEx")
	pImageListCreate      = comctl32.NewProc("ImageList_Create")
	pSetWindowSubclass    = comctl32.NewProc("SetWindowSubclass")
	pDefSubclassProc      = comctl32.NewProc("DefSubclassProc")

	pShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")

	pSetWindowTheme        = uxtheme.NewProc("SetWindowTheme")
	pDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")

	pRegGetValue = advapi32.NewProc("RegGetValueW")
)

const (
	WM_DESTROY         = 0x0002
	WM_SIZE            = 0x0005
	WM_ACTIVATE        = 0x0006
	WM_SETFOCUS        = 0x0007
	WM_KILLFOCUS       = 0x0008
	WM_PAINT           = 0x000F
	WM_CLOSE           = 0x0010
	WM_QUERYENDSESSION = 0x0011
	WM_ERASEBKGND      = 0x0014
	WM_SETTINGCHANGE   = 0x001A
	WM_GETMINMAXINFO   = 0x0024
	WM_DRAWITEM        = 0x002B
	WM_MEASUREITEM     = 0x002C
	WM_SETFONT         = 0x0030
	WM_SETREDRAW       = 0x000B
	WM_NOTIFY          = 0x004E
	WM_KEYDOWN         = 0x0100
	WM_CHAR            = 0x0102
	WM_COMMAND         = 0x0111
	WM_TIMER           = 0x0113
	WM_CTLCOLOREDIT    = 0x0133
	WM_CTLCOLORLISTBOX = 0x0134
	WM_CTLCOLORBTN     = 0x0135
	WM_CTLCOLORSTATIC  = 0x0138
	WM_MOUSEMOVE       = 0x0200
	WM_LBUTTONDOWN     = 0x0201
	WM_LBUTTONUP       = 0x0202
	WM_LBUTTONDBLCLK   = 0x0203
	WM_RBUTTONUP       = 0x0205
	WM_MOUSELEAVE      = 0x02A3
	WM_APP             = 0x8000

	WS_OVERLAPPEDWINDOW = 0x00CF0000
	WS_CAPTION          = 0x00C00000
	WS_SYSMENU          = 0x00080000
	WS_THICKFRAME       = 0x00040000
	WS_MINIMIZEBOX      = 0x00020000
	WS_MAXIMIZEBOX      = 0x00010000
	WS_CHILD            = 0x40000000
	WS_VISIBLE          = 0x10000000
	WS_TABSTOP          = 0x00010000
	WS_VSCROLL          = 0x00200000
	WS_CLIPCHILDREN     = 0x02000000
	WS_POPUP            = 0x80000000
	WS_EX_TOPMOST       = 0x00000008
	WS_EX_DLGMODALFRAME = 0x00000001

	BS_OWNERDRAW = 0x0B
	SS_NOPREFIX  = 0x80
	SS_LEFT      = 0
	SS_ENDELLIP  = 0x4000

	ES_MULTILINE   = 0x4
	ES_PASSWORD    = 0x20
	ES_AUTOVSCROLL = 0x40
	ES_AUTOHSCROLL = 0x80
	ES_NOHIDESEL   = 0x100
	ES_READONLY    = 0x800
	ES_WANTRETURN  = 0x1000
	ES_NUMBER      = 0x2000

	BN_CLICKED       = 0
	BN_DOUBLECLICKED = 5
	EN_CHANGE        = 0x300
	EM_SETSEL        = 0xB1
	EM_SCROLLCARET   = 0xB7
	EM_SETRECT       = 0xB3
	EM_SETLIMITTEXT  = 0xC5
	EM_SETPASSWORD   = 0xCC
	EM_SETCUEBANNER  = 0x1501
	IDOK             = 1
	IDCANCEL         = 2

	SW_HIDE          = 0
	SW_SHOWNORMAL    = 1
	SW_SHOWMAXIMIZED = 3
	SW_SHOW          = 5
	SW_RESTORE       = 9
	SIZE_MINIMIZED   = 1

	SWP_NOSIZE     = 0x1
	SWP_NOMOVE     = 0x2
	SWP_NOZORDER   = 0x4
	SWP_NOACTIVATE = 0x10

	ODS_SELECTED = 0x1
	ODS_DISABLED = 0x4
	ODS_FOCUS    = 0x10
	ODS_NOFOCUS  = 0x200
	ODT_LISTBOX  = 2

	DT_LEFT         = 0
	DT_CENTER       = 0x1
	DT_RIGHT        = 0x2
	DT_VCENTER      = 0x4
	DT_WORDBREAK    = 0x10
	DT_SINGLELINE   = 0x20
	DT_CALCRECT     = 0x400
	DT_NOPREFIX     = 0x800
	DT_END_ELLIPSIS = 0x8000

	VK_RETURN  = 0x0D
	VK_CONTROL = 0x11
	VK_ESCAPE  = 0x1B
	VK_SHIFT   = 0x10
	VK_DELETE  = 0x2E

	// list box (the category list and the status order in Settings)
	LBS_NOTIFY           = 0x1
	LBS_OWNERDRAWFIXED   = 0x10
	LBS_NOINTEGRALHEIGHT = 0x100
	LB_ADDSTRING         = 0x180
	LB_RESETCONTENT      = 0x184
	LB_SETCURSEL         = 0x186
	LB_GETCURSEL         = 0x188
	LBN_SELCHANGE        = 1

	// list view
	LVS_REPORT                   = 0x1
	LVS_SHOWSELALWAYS            = 0x8
	LVS_OWNERDATA                = 0x1000
	LVS_EX_FULLROWSELECT         = 0x20
	LVS_EX_DOUBLEBUFFER          = 0x10000
	LVM_SETBKCOLOR               = 0x1001
	LVM_SETIMAGELIST             = 0x1003
	LVM_GETNEXTITEM              = 0x100C
	LVM_GETITEMRECT              = 0x100E
	LVM_HITTEST                  = 0x1012
	LVM_ENSUREVISIBLE            = 0x1013
	LVM_REDRAWITEMS              = 0x1015
	LVM_GETCOLUMNWIDTH           = 0x101D
	LVM_SETCOLUMNWIDTH           = 0x101E
	LVM_GETHEADER                = 0x101F
	LVM_SETTEXTCOLOR             = 0x1024
	LVM_SETTEXTBKCOLOR           = 0x1026
	LVM_SETITEMSTATE             = 0x102B
	LVM_GETITEMSTATE             = 0x102C
	LVM_SETITEMCOUNT             = 0x102F
	LVM_SETEXTENDEDLISTVIEWSTYLE = 0x1036
	LVM_GETSUBITEMRECT           = 0x1038
	LVM_SUBITEMHITTEST           = 0x1039
	LVM_INSERTCOLUMN             = 0x1061
	LVNI_FOCUSED                 = 0x1
	LVNI_SELECTED                = 0x2
	LVIS_FOCUSED                 = 0x1
	LVIS_SELECTED                = 0x2
	LVCF_FMT                     = 0x1
	LVCF_WIDTH                   = 0x2
	LVCF_TEXT                    = 0x4
	LVCFMT_RIGHT                 = 0x1
	LVSIL_SMALL                  = 1
	HDM_GETITEMRECT              = 0x1207
	HDM_HITTEST                  = 0x1206

	NM_CLICK           = -2
	NM_DBLCLK          = -3
	NM_RCLICK          = -5
	NM_CUSTOMDRAW      = -12
	LVN_ITEMCHANGED    = -101
	LVN_COLUMNCLICK    = -108
	LVN_ODSTATECHANGED = -115
	LVN_KEYDOWN        = -155
	HDN_DIVIDERDBLCLK  = -325
	HDN_ENDTRACK       = -327

	CDDS_PREPAINT        = 0x1
	CDDS_POSTPAINT       = 0x2
	CDDS_ITEMPREPAINT    = 0x10001
	CDRF_SKIPDEFAULT     = 0x4
	CDRF_NOTIFYPOSTPAINT = 0x10
	CDRF_NOTIFYITEMDRAW  = 0x20
	CDIS_SELECTED        = 0x1

	MF_STRING    = 0x0
	MF_GRAYED    = 0x1
	MF_CHECKED   = 0x8
	MF_POPUP     = 0x10
	MF_SEPARATOR = 0x800

	TPM_RETURNCMD   = 0x100
	TPM_RIGHTBUTTON = 0x2

	NIM_ADD     = 0
	NIM_DELETE  = 2
	NIF_MESSAGE = 1
	NIF_ICON    = 2
	NIF_TIP     = 4

	TTS_ALWAYSTIP   = 0x1
	TTS_NOPREFIX    = 0x2
	TTF_IDISHWND    = 0x1
	TTF_SUBCLASS    = 0x10
	TTM_ADDTOOL     = 0x432
	TTM_UPDATETEXT  = 0x439
	TTM_SETMAXWIDTH = 0x418
	TME_LEAVE       = 0x2
)

type RECT struct{ Left, Top, Right, Bottom int32 }
type POINT struct{ X, Y int32 }

type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
	Private uint32
}

type WNDCLASSEX struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type NMHDR struct {
	HwndFrom uintptr
	IdFrom   uintptr
	Code     int32
}

type LVITEM struct {
	Mask      uint32
	Item      int32
	SubItem   int32
	State     uint32
	StateMask uint32
	Text      *uint16
	TextMax   int32
	Image     int32
	Param     uintptr
	Indent    int32
	GroupID   int32
	Columns   uint32
	PuColumns uintptr
	PiColFmt  uintptr
	Group     int32
}

type NMLISTVIEW struct {
	Hdr      NMHDR
	Item     int32
	SubItem  int32
	NewState uint32
	OldState uint32
	Changed  uint32
	Action   POINT
	Param    uintptr
}

type NMITEMACTIVATE struct {
	Hdr      NMHDR
	Item     int32
	SubItem  int32
	NewState uint32
	OldState uint32
	Changed  uint32
	Action   POINT
	Param    uintptr
	KeyFlags uint32
}

type NMLVKEYDOWN struct {
	Hdr   NMHDR
	VKey  uint16
	Flags uint32
}

type NMLVCUSTOMDRAW struct {
	Hdr       NMHDR
	DrawStage uint32
	Hdc       uintptr
	Rc        RECT
	ItemSpec  uintptr
	ItemState uint32
	ItemParam uintptr
	ClrText   uint32
	ClrTextBk uint32
	SubItem   int32
}

type LVCOLUMN struct {
	Mask    uint32
	Fmt     int32
	Cx      int32
	Text    *uint16
	TextMax int32
	SubItem int32
	Image   int32
	Order   int32
}

type LVHITTESTINFO struct {
	Pt                   POINT
	Flags                uint32
	Item, SubItem, Group int32
}

type HDHITTESTINFO struct {
	Pt    POINT
	Flags uint32
	Item  int32
}

type DRAWITEMSTRUCT struct {
	CtlType    uint32
	CtlID      uint32
	ItemID     uint32
	ItemAction uint32
	ItemState  uint32
	HwndItem   uintptr
	Hdc        uintptr
	Rc         RECT
	ItemData   uintptr
}

type MEASUREITEMSTRUCT struct {
	CtlType, CtlID, ItemID, ItemWidth, ItemHeight uint32
	ItemData                                      uintptr
}

type MINMAXINFO struct {
	Reserved     POINT
	MaxSize      POINT
	MaxPosition  POINT
	MinTrackSize POINT
	MaxTrackSize POINT
}

type NOTIFYICONDATA struct {
	Size            uint32
	Hwnd            uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUID            [16]byte
	BalloonIcon     uintptr
}

type TOOLINFO struct {
	Size     uint32
	Flags    uint32
	Hwnd     uintptr
	ID       uintptr
	Rect     RECT
	Instance uintptr
	Text     *uint16
	Param    uintptr
	Reserved uintptr
}

type TRACKMOUSEEVENT struct {
	Size, Flags uint32
	Hwnd        uintptr
	HoverTime   uint32
}

type PAINTSTRUCT struct {
	Hdc       uintptr
	Erase     int32
	Paint     RECT
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

var (
	hInstance uintptr
	dpi       uint32 = 96
)

// sc scales a size in 96-DPI pixels to the screen
func sc(v int) int32 { return int32(v * int(dpi) / 96) }

func imax(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}

func imin(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

func fmax(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func fmin(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

func send(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := pSendMessage.Call(h, uintptr(msg), wp, lp)
	return r
}

func post(h uintptr, msg uint32, wp, lp uintptr) { pPostMessage.Call(h, uintptr(msg), wp, lp) }

func rgb(r, g, b byte) uint32 { return uint32(r) | uint32(g)<<8 | uint32(b)<<16 }

// hex "1C1C1E" -> COLORREF
func hexColor(s string) uint32 {
	var v uint32
	for _, c := range s {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= uint32(c - '0')
		case c >= 'a' && c <= 'f':
			v |= uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v |= uint32(c-'A') + 10
		}
	}
	return rgb(byte(v>>16), byte(v>>8), byte(v))
}

func createWindow(exStyle uint32, class, title string, style uint32, x, y, w, h int32, parent, id uintptr) uintptr {
	hwnd, _, _ := pCreateWindowEx.Call(uintptr(exStyle), uintptr(unsafe.Pointer(u16(class))), uintptr(unsafe.Pointer(u16(title))),
		uintptr(style), uintptr(x), uintptr(y), uintptr(w), uintptr(h), parent, id, hInstance, 0)
	return hwnd
}

func setText(h uintptr, s string) { pSetWindowText.Call(h, uintptr(unsafe.Pointer(u16(s)))) }

func getText(h uintptr) string {
	n, _, _ := pGetWindowTextLength.Call(h)
	buf := make([]uint16, n+1)
	pGetWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func moveWindow(h uintptr, x, y, w, ht int32) {
	pMoveWindow.Call(h, uintptr(x), uintptr(y), uintptr(imax(w, 0)), uintptr(imax(ht, 0)), 1)
}

func show(h uintptr, cmd int) { pShowWindow.Call(h, uintptr(cmd)) }

func showIf(h uintptr, on bool) {
	if on {
		show(h, SW_SHOW)
	} else {
		show(h, SW_HIDE)
	}
}

func visible(h uintptr) bool {
	r, _, _ := pIsWindowVisible.Call(h)
	return r != 0
}

func clientRect(h uintptr) RECT {
	var r RECT
	pGetClientRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r
}

func windowRect(h uintptr) RECT {
	var r RECT
	pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	return r
}

func setWindowTheme(h uintptr, theme string) {
	if theme == "" {
		pSetWindowTheme.Call(h, 0, 0)
		return
	}
	pSetWindowTheme.Call(h, uintptr(unsafe.Pointer(u16(theme))), 0)
}

func dwmSet(h uintptr, attr int, val uint32) {
	pDwmSetWindowAttribute.Call(h, uintptr(attr), uintptr(unsafe.Pointer(&val)), 4)
}

// showPainted shows a new window only once it and its controls have painted: cloaked, Windows would otherwise fade
// in the empty window first (a light flash with dark holes where the controls go)
func showPainted(h uintptr, cmd int) {
	dwmSet(h, 13, 1) // DWMWA_CLOAK
	show(h, cmd)
	pRedrawWindow.Call(h, 0, 0, 0x1|0x4|0x80|0x100) // RDW_INVALIDATE|RDW_ERASE|RDW_ALLCHILDREN|RDW_UPDATENOW
	dwmSet(h, 13, 0)
}

func keyDown(vk int) bool {
	r, _, _ := pGetKeyState.Call(uintptr(vk))
	return int16(r) < 0
}

func focused() uintptr {
	h, _, _ := pGetFocus.Call()
	return h
}

// createFont makes a font px pixels tall at 96 DPI (scaled to the screen)
func createFont(px int, weight int, face string) uintptr {
	h, _, _ := pCreateFont.Call(uintptr(uint32(-sc(px))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(u16(face))))
	return h
}

func brush(c uint32) uintptr {
	h, _, _ := pCreateSolidBrush.Call(uintptr(c))
	return h
}

func fill(hdc uintptr, r RECT, c uint32) {
	br := brush(c)
	pFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), br)
	pDeleteObject.Call(br)
}

// offscreen gives a bitmap to draw r into; flush copies it to hdc in one go (no flicker) and frees it
func offscreen(hdc uintptr, r RECT) (uintptr, func()) {
	mem, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(hdc)
	bmp, _, _ := gdi32.NewProc("CreateCompatibleBitmap").Call(hdc, uintptr(r.Right), uintptr(r.Bottom))
	old, _, _ := pSelectObject.Call(mem, bmp)
	return mem, func() {
		gdi32.NewProc("BitBlt").Call(hdc, 0, 0, uintptr(r.Right), uintptr(r.Bottom), mem, 0, 0, 0x00CC0020) // SRCCOPY
		pSelectObject.Call(mem, old)
		pDeleteObject.Call(bmp)
		gdi32.NewProc("DeleteDC").Call(mem)
	}
}

// blit copies bitmap bmp to hdc's top left, r in size
func blit(hdc, bmp uintptr, r RECT) {
	src, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(hdc)
	old, _, _ := pSelectObject.Call(src, bmp)
	gdi32.NewProc("BitBlt").Call(hdc, 0, 0, uintptr(r.Right), uintptr(r.Bottom), src, 0, 0, 0x00CC0020)
	pSelectObject.Call(src, old)
	gdi32.NewProc("DeleteDC").Call(src)
}

func setClipboard(owner uintptr, text string) bool {
	u := syscall.StringToUTF16(text)
	for i := 0; ; i++ { // another program may have the clipboard open for a moment
		if r, _, _ := pOpenClipboard.Call(owner); r != 0 {
			break
		}
		if i == 10 {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	mem, _, _ := pGlobalAlloc.Call(0x0002, uintptr(len(u)*2)) // GMEM_MOVEABLE
	if mem == 0 {
		return false
	}
	p, _, _ := pGlobalLock.Call(mem)
	copy(unsafe.Slice((*uint16)(unsafe.Pointer(p)), len(u)), u)
	pGlobalUnlock.Call(mem)
	if r, _, _ := pSetClipboardData.Call(13, mem); r == 0 { // CF_UNICODETEXT
		pGlobalFree.Call(mem)
		return false
	}
	return true
}

// allowDark marks one window as dark-capable (uxtheme ordinal 133 AllowDarkModeForWindow)
func allowDark(h uintptr, on bool) {
	if uxtheme.Load() != nil {
		return
	}
	if f, _, _ := pGetProcAddress.Call(uxtheme.Handle(), 133); f != 0 {
		v := uintptr(0)
		if on {
			v = 1
		}
		syscall.SyscallN(f, h, v)
	}
}

// setAppDarkMode: uxtheme's unnamed dark-mode switch (ordinal 135 SetPreferredAppMode; 136 FlushMenuThemes),
// used by most dark Win32 apps for dark scrollbars and menus. Missing on old Windows: then nothing happens.
func setAppDarkMode(dark bool) {
	if uxtheme.Load() != nil {
		return
	}
	mode := uintptr(3) // ForceLight
	if dark {
		mode = 2 // ForceDark
	}
	if f, _, _ := pGetProcAddress.Call(uxtheme.Handle(), 135); f != 0 {
		syscall.SyscallN(f, mode)
	}
	if f, _, _ := pGetProcAddress.Call(uxtheme.Handle(), 136); f != 0 {
		syscall.SyscallN(f)
	}
}

// systemDark reports whether Windows is set to dark mode for apps
func systemDark() bool {
	var v, size uint32 = 1, 4
	key := `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	r, _, _ := pRegGetValue.Call(0x80000001, uintptr(unsafe.Pointer(u16(key))), uintptr(unsafe.Pointer(u16("AppsUseLightTheme"))),
		0x10, 0, uintptr(unsafe.Pointer(&v)), uintptr(unsafe.Pointer(&size))) // HKEY_CURRENT_USER, RRF_RT_REG_DWORD
	return r == 0 && v == 0
}

func trackLeave(h uintptr) {
	t := TRACKMOUSEEVENT{Flags: TME_LEAVE, Hwnd: h}
	t.Size = uint32(unsafe.Sizeof(t))
	pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&t)))
}

func textWidth(hdc uintptr, s string, font uintptr) int32 {
	old, _, _ := pSelectObject.Call(hdc, font)
	var r RECT
	pDrawText.Call(hdc, uintptr(unsafe.Pointer(u16(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), DT_CALCRECT|DT_SINGLELINE|DT_NOPREFIX)
	pSelectObject.Call(hdc, old)
	return r.Right - r.Left
}

// textHeight is how tall s wraps to in width w
func textHeight(hwnd uintptr, s string, font uintptr, w int32) int32 {
	hdc, _, _ := user32.NewProc("GetDC").Call(hwnd)
	defer user32.NewProc("ReleaseDC").Call(hwnd, hdc)
	old, _, _ := pSelectObject.Call(hdc, font)
	r := RECT{0, 0, w, 0}
	pDrawText.Call(hdc, uintptr(unsafe.Pointer(u16(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), DT_CALCRECT|DT_WORDBREAK|DT_NOPREFIX)
	pSelectObject.Call(hdc, old)
	return r.Bottom
}

func cursorPos() POINT {
	var pt POINT
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt
}

// ---------------- GDI+: anti-aliased shapes ----------------
// Go's syscall copies the first four arguments into the XMM registers too, so float32 bits can be passed as uintptr.

var (
	gdiplus                  = syscall.NewLazyDLL("gdiplus.dll")
	pGdiplusStartup          = gdiplus.NewProc("GdiplusStartup")
	pGdipCreateFromHDC       = gdiplus.NewProc("GdipCreateFromHDC")
	pGdipDeleteGraphics      = gdiplus.NewProc("GdipDeleteGraphics")
	pGdipSetSmoothingMode    = gdiplus.NewProc("GdipSetSmoothingMode")
	pGdipSetPixelOffsetMode  = gdiplus.NewProc("GdipSetPixelOffsetMode")
	pGdipCreatePath          = gdiplus.NewProc("GdipCreatePath")
	pGdipAddPathArc          = gdiplus.NewProc("GdipAddPathArc")
	pGdipClosePathFigure     = gdiplus.NewProc("GdipClosePathFigure")
	pGdipDeletePath          = gdiplus.NewProc("GdipDeletePath")
	pGdipCreateSolidFill     = gdiplus.NewProc("GdipCreateSolidFill")
	pGdipFillPath            = gdiplus.NewProc("GdipFillPath")
	pGdipFillEllipse         = gdiplus.NewProc("GdipFillEllipse")
	pGdipDeleteBrush         = gdiplus.NewProc("GdipDeleteBrush")
	pGdipCreatePen1          = gdiplus.NewProc("GdipCreatePen1")
	pGdipSetPenLineCap197819 = gdiplus.NewProc("GdipSetPenLineCap197819")
	pGdipSetPenLineJoin      = gdiplus.NewProc("GdipSetPenLineJoin")
	pGdipDrawLinesI          = gdiplus.NewProc("GdipDrawLinesI")
	pGdipDeletePen           = gdiplus.NewProc("GdipDeletePen")
)

func startGdiplus() {
	in := struct {
		Version              uint32
		Callback             uintptr
		NoBgThread, NoCodecs int32
	}{Version: 1}
	var token uintptr
	pGdiplusStartup.Call(uintptr(unsafe.Pointer(&token)), uintptr(unsafe.Pointer(&in)), 0)
}

func f32(v float32) uintptr { return uintptr(math.Float32bits(v)) }

// argb turns a GDI color (0x00BBGGRR) into an opaque GDI+ one (0xFFRRGGBB)
func argb(c uint32) uintptr {
	return uintptr(0xFF000000 | (c&0xFF)<<16 | c&0xFF00 | (c>>16)&0xFF)
}

// smooth returns GDI+ graphics on hdc with anti-aliasing on; pixel edges sit on whole coordinates, like GDI's
func smooth(hdc uintptr) uintptr {
	var g uintptr
	pGdipCreateFromHDC.Call(hdc, uintptr(unsafe.Pointer(&g)))
	pGdipSetSmoothingMode.Call(g, 4)   // SmoothingModeAntiAlias
	pGdipSetPixelOffsetMode.Call(g, 4) // PixelOffsetModeHalf
	return g
}

// fillRounded fills the rounded rectangle l,t,r,b (r and b exclusive, as in a RECT)
func fillRounded(g uintptr, l, t, r, b, rad float32, color uint32) {
	if r-l < 1 || b-t < 1 {
		return
	}
	rad = fmax(fmin(fmin(rad, (r-l)/2), (b-t)/2), 0.5)
	var path, br uintptr
	pGdipCreatePath.Call(0, uintptr(unsafe.Pointer(&path)))
	d := 2 * rad
	for _, a := range [][3]float32{{l, t, 180}, {r - d, t, 270}, {r - d, b - d, 0}, {l, b - d, 90}} {
		pGdipAddPathArc.Call(path, f32(a[0]), f32(a[1]), f32(d), f32(d), f32(a[2]), f32(90))
	}
	pGdipClosePathFigure.Call(path)
	pGdipCreateSolidFill.Call(argb(color), uintptr(unsafe.Pointer(&br)))
	pGdipFillPath.Call(g, br, path)
	pGdipDeleteBrush.Call(br)
	pGdipDeletePath.Call(path)
}

// fillCircle draws a filled anti-aliased circle centred on x,y
func fillCircle(hdc uintptr, x, y, r float32, color uint32) {
	g := smooth(hdc)
	var br uintptr
	pGdipCreateSolidFill.Call(argb(color), uintptr(unsafe.Pointer(&br)))
	pGdipFillEllipse.Call(g, br, f32(x-r), f32(y-r), f32(2*r), f32(2*r))
	pGdipDeleteBrush.Call(br)
	pGdipDeleteGraphics.Call(g)
}

// smoothLines draws a polyline with round joins and ends
func smoothLines(hdc uintptr, pts []POINT, color uint32, width int32) {
	g := smooth(hdc)
	var pen uintptr
	pGdipCreatePen1.Call(argb(color), f32(float32(width)), 2, uintptr(unsafe.Pointer(&pen))) // UnitPixel
	pGdipSetPenLineCap197819.Call(pen, 2, 2, 2)
	pGdipSetPenLineJoin.Call(pen, 2)
	pGdipDrawLinesI.Call(g, pen, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)))
	pGdipDeletePen.Call(pen)
	pGdipDeleteGraphics.Call(g)
}

// windowOfExe finds the main window of the running copy of exe (another copy, installed in another folder, has
// the same window class). If none matches by path, the first window found.
func windowOfExe(class, exe string) uintptr {
	first := uintptr(0)
	for h := uintptr(0); ; {
		h, _, _ = pFindWindowEx.Call(0, h, uintptr(unsafe.Pointer(u16(class))), 0)
		if h == 0 {
			return first
		}
		if first == 0 {
			first = h
		}
		var pid uint32
		pGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&pid)))
		p, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
		if p == 0 {
			continue
		}
		buf := make([]uint16, 1024)
		n := uint32(len(buf))
		r, _, _ := pQueryImageName.Call(p, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		pCloseHandle.Call(p)
		if r != 0 && strings.EqualFold(syscall.UTF16ToString(buf[:n]), exe) {
			return h
		}
	}
}
