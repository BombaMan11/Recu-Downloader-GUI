//go:build windows

package ui

// One small modal window for every question: a title, the text, an optional tick box or text box, and the buttons.

import (
	"syscall"
	"unsafe"
)

type askOpts struct {
	title, text string
	ok          string // the main button's label
	okOnly      bool   // just a message: one OK button
	danger      bool   // the main button is red (it deletes or removes)
	check       string // a tick box under the text
	checkOK     string // the main button's label while the box is ticked
	input       string // a text box with this text ("" = none; " " = empty)
	inputHint   string
	inWindow    bool // a card inside owner's client area over a greyed snapshot of it, not a window of its own
}

type askResult struct {
	ok, checked bool
	text        string
}

type dialog struct {
	o                 askOpts
	hwnd, owner       uintptr
	edit, btnOK, btnX uintptr
	btnCheck          uintptr
	checked, done, ok bool
	textTop, textH    int32
	text              string
	card              RECT    // inWindow: where the card sits in the client area
	snap              uintptr // inWindow: bitmap of the greyed client area
}

func (d *dialog) finish(ok bool) {
	if d.done {
		return
	}
	d.ok, d.done = ok, true
	if d.edit != 0 {
		d.text = getText(d.edit)
	}
}

// ask shows the question over owner and waits for the answer
func (a *App) ask(owner uintptr, o askOpts) askResult {
	if a.dlg != nil || a.quitting {
		return askResult{}
	}
	d := &dialog{o: o, owner: owner}
	a.dlg = d
	defer func() { a.dlg = nil }()

	w := sc(460)
	pad := sc(24)
	d.textTop = pad + sc(32)
	d.textH = textHeight(a.hwnd, o.text, a.f.ui, w-2*pad)
	h := d.textTop + d.textH + sc(20)
	if o.check != "" {
		h += sc(34)
	}
	if o.input != "" {
		h += sc(44)
	}
	h += sc(36) + pad // buttons
	var ox, oy int32  // where the card's top left sits in d.hwnd (inWindow), else 0
	prevFocus := focused()
	if o.inWindow {
		cr := clientRect(owner)
		// the controls must clip what lies over them, or their own repaints (focus, hover) land on top of the grey
		getWindow, getLong, setLong := user32.NewProc("GetWindow"), user32.NewProc("GetWindowLongPtrW"), user32.NewProc("SetWindowLongPtrW")
		for c, _, _ := getWindow.Call(owner, 5); c != 0; c, _, _ = getWindow.Call(c, 2) { // GW_CHILD, then GW_HWNDNEXT
			st, _, _ := getLong.Call(c, ^uintptr(15)) // GWL_STYLE (-16)
			setLong.Call(c, ^uintptr(15), st|0x04000000)
			pSetWindowPos.Call(c, 0, 0, 0, 0, 0, 0x1|0x2|0x4|0x10|0x20) // NOSIZE|NOMOVE|NOZORDER|NOACTIVATE|FRAMECHANGED
		}
		ox, oy = (cr.Right-w)/2, (cr.Bottom-h)/2
		d.card = RECT{ox, oy, ox + w, oy + h}
		d.snap = greySnapshot(owner, cr)
		d.hwnd = createWindow(0, dialogClass, "", WS_CHILD|0x04000000 /*WS_CLIPSIBLINGS*/, 0, 0, cr.Right, cr.Bottom, owner, 0)
		pSetWindowPos.Call(d.hwnd, 0, 0, 0, 0, 0, 0x1|0x2|0x10) // HWND_TOP, SWP_NOSIZE|SWP_NOMOVE|SWP_NOACTIVATE: above every control
	} else {
		// outer size for this client size
		r := RECT{0, 0, w, h}
		style := uint32(WS_POPUP | WS_CAPTION | WS_SYSMENU)
		pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&r)), uintptr(style), 0, WS_EX_DLGMODALFRAME)
		ow := windowRect(owner)
		ww, wh := r.Right-r.Left, r.Bottom-r.Top
		d.hwnd = createWindow(WS_EX_DLGMODALFRAME, dialogClass, o.title, style, (ow.Left+ow.Right-ww)/2, (ow.Top+ow.Bottom-wh)/2, ww, wh, owner, 0)
		themeFrame(d.hwnd)
	}

	y := d.textTop + d.textH + sc(16)
	if o.check != "" {
		d.btnCheck = a.addButton(d.hwnd, 3, o.check, &button{kind: kindCheck, on: func() bool { return d.checked }})
		moveWindow(d.btnCheck, ox+pad, oy+y, w-2*pad, sc(26))
		y += sc(34)
	}
	if o.input != "" {
		d.edit = createWindow(0, "EDIT", "", WS_CHILD|WS_VISIBLE|WS_TABSTOP|ES_AUTOHSCROLL, ox+pad+sc(10), oy+y+sc(8), w-2*pad-sc(20), sc(20), d.hwnd, 4)
		send(d.edit, WM_SETFONT, a.f.ui, 0)
		if o.input != " " {
			setText(d.edit, o.input)
		}
		send(d.edit, EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(u16(o.inputHint))))
		y += sc(44)
	}
	bw, bh := sc(150), sc(36)
	kind := kindPrimary
	d.btnOK = a.addButton(d.hwnd, IDOK, o.ok, &button{kind: kind, danger: o.danger})
	moveWindow(d.btnOK, ox+w-pad-bw, oy+h-pad-bh, bw, bh)
	if !o.okOnly {
		d.btnX = a.addButton(d.hwnd, IDCANCEL, "Cancel", &button{kind: kindButton})
		moveWindow(d.btnX, ox+w-pad-2*bw-sc(8), oy+h-pad-bh, bw, bh)
	}
	if !o.inWindow { // a child of a disabled window gets no input either; inWindow covers the controls instead
		pEnableWindow.Call(owner, 0)
	}
	show(d.hwnd, SW_SHOW)
	if d.edit != 0 {
		pSetFocus.Call(d.edit)
		send(d.edit, EM_SETSEL, 0, ^uintptr(0))
	} else {
		pSetFocus.Call(d.btnOK)
	}

	var m MSG
	for !d.done {
		if r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			post(0, 0x12, 0, 0) // WM_QUIT again, for the main loop
			break
		}
		if a.filter(&m) {
			continue
		}
		if m.Message == WM_KEYDOWN && (m.WParam == VK_RETURN || m.WParam == VK_ESCAPE) {
			d.finish(m.WParam == VK_RETURN)
			continue
		}
		if r, _, _ := pIsDialogMessage.Call(d.hwnd, uintptr(unsafe.Pointer(&m))); r != 0 {
			continue
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	if !o.inWindow {
		pEnableWindow.Call(owner, 1)
	}
	for _, b := range []uintptr{d.btnOK, d.btnX, d.btnCheck} {
		delete(a.buttons, b)
	}
	pDestroyWindow.Call(d.hwnd)
	if d.snap != 0 {
		pDeleteObject.Call(d.snap)
	}
	if r, _, _ := pIsWindow.Call(owner); r != 0 {
		pSetForeground.Call(owner)
		if r, _, _ := pIsWindow.Call(prevFocus); o.inWindow && r != 0 {
			pSetFocus.Call(prevFocus)
		}
	}
	return askResult{ok: d.ok, checked: d.checked, text: d.text}
}

// greySnapshot copies owner's client area, controls included, and lays grey over it at about 60%
func greySnapshot(owner uintptr, cr RECT) uintptr {
	screen, _, _ := user32.NewProc("GetDC").Call(owner)
	defer user32.NewProc("ReleaseDC").Call(owner, screen)
	mem, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(screen)
	defer gdi32.NewProc("DeleteDC").Call(mem)
	bmp, _, _ := gdi32.NewProc("CreateCompatibleBitmap").Call(screen, uintptr(cr.Right), uintptr(cr.Bottom))
	old, _, _ := pSelectObject.Call(mem, bmp)
	defer pSelectObject.Call(mem, old)
	user32.NewProc("PrintWindow").Call(owner, mem, 1|2) // PW_CLIENTONLY | PW_RENDERFULLCONTENT

	grey, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(screen)
	defer gdi32.NewProc("DeleteDC").Call(grey)
	px, _, _ := gdi32.NewProc("CreateCompatibleBitmap").Call(screen, 1, 1)
	defer pDeleteObject.Call(px)
	oldPx, _, _ := pSelectObject.Call(grey, px)
	defer pSelectObject.Call(grey, oldPx)
	fill(grey, RECT{0, 0, 1, 1}, 0x808080) // mid grey: a darker one vanishes on the dark theme
	// BLENDFUNCTION{AC_SRC_OVER, 0, alpha 153 (60%), 0} packed into one DWORD
	syscall.NewLazyDLL("msimg32.dll").NewProc("AlphaBlend").Call(mem, 0, 0, uintptr(cr.Right), uintptr(cr.Bottom), grey, 0, 0, 1, 1, 153<<16)
	return bmp
}

func (a *App) dialogProc(h uintptr, msg uint32, wp, lp uintptr) uintptr {
	d := a.dlg
	if d == nil || d.hwnd != h && d.hwnd != 0 {
		r, _, _ := pDefWindowProc.Call(h, uintptr(msg), wp, lp)
		return r
	}
	switch msg {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		var ps PAINTSTRUCT
		screen, _, _ := pBeginPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		r := clientRect(h)
		hdc, flush := offscreen(screen, r)
		c := r // the card
		if d.o.inWindow {
			c = d.card
			blit(hdc, d.snap, r)
			roundRect(hdc, c, pal.bg, pal.border, 12)
		} else {
			fill(hdc, r, pal.bg)
		}
		pad := sc(24)
		drawText(hdc, d.o.title, RECT{c.Left + pad, c.Top + pad - sc(4), c.Right - pad, c.Top + d.textTop}, pal.text, a.f.title, DT_LEFT|DT_SINGLELINE|DT_END_ELLIPSIS)
		drawText(hdc, d.o.text, RECT{c.Left + pad, c.Top + d.textTop, c.Right - pad, c.Top + d.textTop + d.textH}, pal.text2, a.f.ui, DT_LEFT|DT_WORDBREAK)
		if d.edit != 0 {
			er := windowRect(d.edit)
			tl := POINT{er.Left, er.Top}
			pScreenToClient.Call(h, uintptr(unsafe.Pointer(&tl)))
			edge := pal.border
			if focused() == d.edit {
				edge = pal.accent
			}
			roundRect(hdc, RECT{c.Left + pad, tl.Y - sc(8), c.Right - pad, tl.Y + sc(28)}, pal.list, edge, 8)
		}
		flush()
		pEndPaint.Call(h, uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_LBUTTONDOWN:
		if x, y := int32(int16(lp)), int32(int16(lp>>16)); d.o.inWindow &&
			(x < d.card.Left || x >= d.card.Right || y < d.card.Top || y >= d.card.Bottom) {
			d.finish(false) // a click on the grey cancels
		}
		return 0
	case WM_CTLCOLOREDIT:
		pSetTextColor.Call(wp, uintptr(pal.text))
		pSetBkColor.Call(wp, uintptr(pal.list))
		return a.brList
	case WM_DRAWITEM:
		a.drawButton((*DRAWITEMSTRUCT)(unsafe.Pointer(lp)))
		return 1
	case WM_COMMAND:
		switch {
		case lp == d.btnOK:
			d.finish(true)
		case lp == d.btnX:
			d.finish(false)
		case lp == d.btnCheck && d.btnCheck != 0:
			d.checked = !d.checked
			label := d.o.ok
			if d.checked && d.o.checkOK != "" {
				label = d.o.checkOK
			}
			a.buttons[d.btnOK].label = label
			pInvalidateRect.Call(d.btnCheck, 0, 0)
			pInvalidateRect.Call(d.btnOK, 0, 0)
		case lp == d.edit && (wp>>16 == 0x100 || wp>>16 == 0x200):
			pInvalidateRect.Call(h, 0, 0)
		}
		return 0
	case WM_CLOSE:
		d.finish(false)
		return 0
	}
	r, _, _ := pDefWindowProc.Call(h, uintptr(msg), wp, lp)
	return r
}
