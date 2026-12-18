//go:build windows

package ui

// Recurbate's one look, dark and light: graphite neutrals and one amber accent (a rack light on the night shift). The accent marks the selection (a thin
// spine on the left of the row), the progress bars and keyboard focus, nothing else. Status colours only carry
// meaning (downloading, finished, waiting, error). Every icon is a glyph from Windows' own icon font, so it stays
// sharp at any size and DPI.

import (
	"os"
	"unsafe"
)

type palette struct {
	dark    bool
	bg      uint32 // window, bars
	list    uint32 // the table and text boxes
	hover   uint32 // a row or button under the mouse
	raised  uint32 // buttons, selected row
	lift    uint32 // a button under the mouse
	pressed uint32 // pressed button, chosen segment
	border  uint32 // hairlines
	text    uint32
	text2   uint32 // labels, secondary
	muted   uint32 // hints, inactive rows
	accent  uint32
	onAcc   uint32 // text on the accent
	ok      uint32
	warn    uint32
	err     uint32
	primary uint32 // the one main button (Add): a neutral fill
	onPrim  uint32
}

var darkPal = palette{dark: true,
	bg: hexColor("1B1B1D"), list: hexColor("1F1F22"), hover: hexColor("27272B"), raised: hexColor("2D2D31"), lift: hexColor("343439"),
	pressed: hexColor("3B3B40"), border: hexColor("323237"), text: hexColor("ECECEE"), text2: hexColor("A8A8B0"), muted: hexColor("6E6E76"),
	accent: hexColor("E3A33B"), onAcc: hexColor("1B1B1D"), ok: hexColor("62B47C"), warn: hexColor("E0824B"), err: hexColor("E5615C"),
	primary: hexColor("ECECEE"), onPrim: hexColor("1B1B1D"),
}

var lightPal = palette{
	bg: hexColor("F5F5F6"), list: hexColor("FFFFFF"), hover: hexColor("F0F0F2"), raised: hexColor("E9E9EC"), lift: hexColor("E2E2E6"),
	pressed: hexColor("D9D9DE"), border: hexColor("DDDDE1"), text: hexColor("1C1C1E"), text2: hexColor("55555D"), muted: hexColor("8A8A92"),
	accent: hexColor("A86B0F"), onAcc: hexColor("FFFFFF"), ok: hexColor("2E7D4A"), warn: hexColor("B4561A"), err: hexColor("C0392F"),
	primary: hexColor("1C1C1E"), onPrim: hexColor("FFFFFF"),
}

var pal = darkPal

// Segoe Fluent Icons (Windows 11) and Segoe MDL2 Assets (Windows 10) share these code points
const (
	icoPlay     = "\uE768"
	icoPause    = "\uE769"
	icoBolt     = "\uE945"
	icoTop      = "\uE898"
	icoUp       = "\uE74A"
	icoDown     = "\uE74B"
	icoBottom   = "\uE896"
	icoPlaylist = "\uE8FD"
	icoExpand   = "\uE8C4"
	icoTrash    = "\uE74D"
	icoSwap     = "\uE8AB"
	icoBroom    = "\uEA99"
	icoFolder   = "\uE838"
	icoSettings = "\uE713"
	icoClip     = "\uE77F"
	icoKey      = "\uE8D7"
	icoAutoKey  = "\uE895" // Sync: the cookie is picked up from copies by itself
	icoPower    = "\uE7E8"
	icoAdd      = "\uE710"
	icoMinus    = "\uE738"
	icoChevron  = "\uE70D"
	icoCheck    = "\uE73E"
	icoWarn     = "\uE7BA"
)

func iconFontName() string {
	if _, err := os.Stat(`C:\Windows\Fonts\SegoeIcons.ttf`); err == nil {
		return "Segoe Fluent Icons"
	}
	return "Segoe MDL2 Assets"
}

func uiFontName() string {
	if _, err := os.Stat(`C:\Windows\Fonts\SegUIVar.ttf`); err == nil {
		return "Segoe UI Variable Text"
	}
	return "Segoe UI"
}

type fonts struct {
	ui, strong, small, title, num, icon, iconSmall uintptr // num: classic Segoe UI, whose digits all have one width (Variable's 1 is narrower)
}

func makeFonts() fonts {
	ui, ico := uiFontName(), iconFontName()
	return fonts{
		ui: createFont(13, 400, ui), strong: createFont(13, 600, ui), small: createFont(12, 400, ui),
		title: createFont(16, 600, ui), num: createFont(13, 400, "Segoe UI"), icon: iconFont(16, ico), iconSmall: iconFont(12, ico),
	}
}

// iconFont: grey anti-aliasing, as ClearType gives thin icon strokes coloured fringes
func iconFont(px int, face string) uintptr {
	h, _, _ := pCreateFont.Call(uintptr(uint32(-sc(px))), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(u16(face))))
	return h
}

// roundRect fills r with rounded corners and a 1 px edge (none when edge == fill), anti-aliased
func roundRect(hdc uintptr, r RECT, fillC, edge uint32, radius int) {
	g := smooth(hdc)
	l, t, rt, b, rad := float32(r.Left), float32(r.Top), float32(r.Right), float32(r.Bottom), float32(sc(radius))
	fillRounded(g, l, t, rt, b, rad, edge)
	if fillC != edge {
		fillRounded(g, l+1, t+1, rt-1, b-1, rad-1, fillC)
	}
	pGdipDeleteGraphics.Call(g)
}

func drawText(hdc uintptr, s string, r RECT, color uint32, font uintptr, flags uint32) {
	pSetBkMode.Call(hdc, 1) // TRANSPARENT
	pSetTextColor.Call(hdc, uintptr(color))
	old, _, _ := pSelectObject.Call(hdc, font)
	pDrawText.Call(hdc, uintptr(unsafe.Pointer(u16(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), uintptr(flags|DT_NOPREFIX))
	pSelectObject.Call(hdc, old)
}

// darkFrame gives a top-level window a title bar in the palette's colours (Windows 11; Windows 10 only goes dark)
func themeFrame(h uintptr) {
	v := uint32(0)
	if pal.dark {
		v = 1
	}
	dwmSet(h, 20, v)          // DWMWA_USE_IMMERSIVE_DARK_MODE
	dwmSet(h, 35, pal.bg)     // DWMWA_CAPTION_COLOR
	dwmSet(h, 36, pal.text)   // DWMWA_TEXT_COLOR
	dwmSet(h, 34, pal.border) // DWMWA_BORDER_COLOR
}

// themeControl gives a scrolling control (list, text box) scrollbars in the palette's mode
func themeControl(h uintptr, kind string) {
	allowDark(h, pal.dark)
	if pal.dark {
		setWindowTheme(h, "DarkMode_"+kind)
	} else {
		setWindowTheme(h, kind)
	}
}

// drawCheck draws a check box in box: accent filled with a tick when on, a dash when mixed
func drawCheck(hdc uintptr, box RECT, on, mixed, hot bool) {
	face, edge := pal.list, pal.text2
	if on || mixed {
		face, edge = pal.accent, pal.accent
	} else if hot {
		edge = pal.text
	}
	roundRect(hdc, box, face, edge, 4)
	w := box.Right - box.Left
	switch {
	case on:
		pts := []POINT{{box.Left + w*22/100, box.Top + w*52/100}, {box.Left + w*42/100, box.Top + w*72/100}, {box.Left + w*78/100, box.Top + w*30/100}}
		smoothLines(hdc, pts, pal.onAcc, imax(sc(2), 2))
	case mixed:
		smoothLines(hdc, []POINT{{box.Left + w*28/100, box.Top + w/2}, {box.Left + w*72/100, box.Top + w/2}}, pal.onAcc, imax(sc(2), 2))
	}
}

// serverColor: the colour of a server's dot, a little brighter on dark
func serverColor(index int) uint32 {
	l := 0.42
	if pal.dark {
		l = 0.62
	}
	r, g, b := hsl(serverHue(index), 0.55, l)
	return rgb(r, g, b)
}

func statusColor(kind string) uint32 {
	switch kind {
	case "downloading":
		return pal.accent
	case "complete":
		return pal.ok
	case "error":
		return pal.err
	case "paused", "inactive":
		return pal.muted
	}
	return pal.text2
}
