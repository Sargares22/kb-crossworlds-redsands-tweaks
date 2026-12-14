//go:build windows

package main

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"kbtweak/kbdata"
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modOle32    = syscall.NewLazyDLL("ole32.dll")
	modComctl32 = syscall.NewLazyDLL("comctl32.dll")

	procRegisterClassExW     = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW      = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW       = modUser32.NewProc("DefWindowProcW")
	procShowWindow           = modUser32.NewProc("ShowWindow")
	procUpdateWindow         = modUser32.NewProc("UpdateWindow")
	procGetMessageW          = modUser32.NewProc("GetMessageW")
	procTranslateMessage     = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW     = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage      = modUser32.NewProc("PostQuitMessage")
	procPostMessageW         = modUser32.NewProc("PostMessageW")
	procSendMessageW         = modUser32.NewProc("SendMessageW")
	procGetWindowTextLengthW = modUser32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW       = modUser32.NewProc("GetWindowTextW")
	procSetWindowTextW       = modUser32.NewProc("SetWindowTextW")
	procEnableWindow         = modUser32.NewProc("EnableWindow")
	procLoadCursorW          = modUser32.NewProc("LoadCursorW")
	procGetSystemMetrics     = modUser32.NewProc("GetSystemMetrics")
	procAdjustWindowRectEx   = modUser32.NewProc("AdjustWindowRectEx")
	procMessageBoxW          = modUser32.NewProc("MessageBoxW")
	procGetSysColorBrush     = modUser32.NewProc("GetSysColorBrush")
	procGetDC                = modUser32.NewProc("GetDC")
	procReleaseDC            = modUser32.NewProc("ReleaseDC")
	procIsDialogMessageW     = modUser32.NewProc("IsDialogMessageW")

	procCreateFontW   = modGdi32.NewProc("CreateFontW")
	procDeleteObject  = modGdi32.NewProc("DeleteObject")
	procGetDeviceCaps = modGdi32.NewProc("GetDeviceCaps")
	procSetBkMode     = modGdi32.NewProc("SetBkMode")
	procSetTextColor  = modGdi32.NewProc("SetTextColor")

	procGetModuleHandleW = modKernel32.NewProc("GetModuleHandleW")

	procSHBrowseForFolderW   = modShell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW = modShell32.NewProc("SHGetPathFromIDListW")

	procCoInitializeEx       = modOle32.NewProc("CoInitializeEx")
	procCoTaskMemFree        = modOle32.NewProc("CoTaskMemFree")
	procInitCommonControlsEx = modComctl32.NewProc("InitCommonControlsEx")
)

const (
	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsChild       = 0x40000000
	wsVisible     = 0x10000000
	wsTabStop     = 0x00010000
	wsVScroll     = 0x00200000
	wsExClientEdg = 0x00000200

	bsPushButton    = 0x00000000
	bsDefPushButton = 0x00000001
	bsAutoCheckBox  = 0x00000003
	bsGroupBox      = 0x00000007

	esMultiline   = 0x0004
	esAutoVScroll = 0x0040
	esAutoHScroll = 0x0080
	esReadOnly    = 0x0800

	wmDestroy        = 0x0002
	wmCommand        = 0x0111
	wmSetFont        = 0x0030
	wmCtlColorStatic = 0x0138
	wmApp            = 0x8000
	wmAppLog         = wmApp + 1
	wmAppDone        = wmApp + 2

	bmGetCheck   = 0x00F0
	bmSetCheck   = 0x00F1
	bstUnchecked = 0
	bstChecked   = 1

	emSetSel      = 0x00B1
	emReplaceSel  = 0x00C2
	emScrollCaret = 0x00B7

	enChange = 0x0300

	swShow        = 5
	colorBtnFace  = 15
	transparentBk = 1
	logPixelsY    = 90
	smCxScreen    = 0
	smCyScreen    = 1
	idcArrow      = 32512

	mbYesNo        = 0x00000004
	mbIconQuestion = 0x00000020
	mbIconWarning  = 0x00000030
	idYes          = 6

	bifReturnOnlyFSDirs  = 0x0001
	bifNewDialogStyle    = 0x0040
	bifNoNewFolderButton = 0x0200

	idEditPath     = 101
	idBtnBrowse    = 102
	idLblStatus    = 103
	idChkRedSands  = 200
	idChkUpgrade   = 201
	idChkExp       = 202
	idChkShops     = 203
	idChkBorder    = 204
	idBtnApply     = 301
	idBtnCheck     = 302
	idBtnUninstall = 303
	idEditLog      = 401
)

type wndClassExW struct {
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

type rectW struct {
	Left, Top, Right, Bottom int32
}

type msgW struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
}

type browseInfoW struct {
	Owner       uintptr
	Root        uintptr
	DisplayName *uint16
	Title       *uint16
	Flags       uint32
	Callback    uintptr
	LParam      uintptr
	Image       int32
}

type initCommonControlsExStruct struct {
	Size uint32
	ICC  uint32
}

type guiApp struct {
	hwnd       uintptr
	hInst      uintptr
	dpi        int
	fontNormal uintptr
	fontBold   uintptr
	fontMono   uintptr

	edPath      uintptr
	btnBrowse   uintptr
	lblStatus   uintptr
	chkRedSands uintptr
	chkUpgrade  uintptr
	chkExp      uintptr
	chkShops    uintptr
	chkBorder   uintptr
	btnApply    uintptr
	btnCheck    uintptr
	btnUninst   uintptr
	edLog       uintptr
	dimLabels   map[uintptr]bool

	backupOverride string
	packPath       string
	busy           bool
	logMu          sync.Mutex
	logQueue       []string
}

var activeApp *guiApp

func u16p(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func (a *guiApp) s(px int) int32 {
	return int32((px*a.dpi + 48) / 96)
}

func (a *guiApp) makeFont(face string, pt int, weight int32) uintptr {
	h := -((pt*a.dpi + 36) / 72)
	r, _, _ := procCreateFontW.Call(
		uintptr(int32(h)), 0, 0, 0,
		uintptr(weight),
		0, 0, 0,
		1, // DEFAULT_CHARSET
		0, 0, 5, 0,
		uintptr(unsafe.Pointer(u16p(face))),
	)
	return r
}

func (a *guiApp) createCtrl(exStyle uint32, class, text string, style uint32, x, y, w, h, id int, font uintptr) uintptr {
	hw, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(u16p(class))),
		uintptr(unsafe.Pointer(u16p(text))),
		uintptr(wsChild|wsVisible|style),
		uintptr(a.s(x)), uintptr(a.s(y)), uintptr(a.s(w)), uintptr(a.s(h)),
		a.hwnd, uintptr(id), a.hInst, 0,
	)
	if font != 0 {
		procSendMessageW.Call(hw, wmSetFont, font, 1)
	}
	return hw
}

func getCtrlText(hw uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hw)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hw, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func setCtrlText(hw uintptr, s string) {
	procSetWindowTextW.Call(hw, uintptr(unsafe.Pointer(u16p(s))))
}

func isChecked(hw uintptr) bool {
	r, _, _ := procSendMessageW.Call(hw, bmGetCheck, 0, 0)
	return r == bstChecked
}

func setChecked(hw uintptr, v bool) {
	st := uintptr(bstUnchecked)
	if v {
		st = bstChecked
	}
	procSendMessageW.Call(hw, bmSetCheck, st, 0)
}

func enableCtrl(hw uintptr, en bool) {
	v := uintptr(0)
	if en {
		v = 1
	}
	procEnableWindow.Call(hw, v)
}

func (a *guiApp) setBusy(busy bool) {
	a.busy = busy
	en := !busy
	for _, hw := range []uintptr{a.edPath, a.btnBrowse, a.chkRedSands, a.chkUpgrade, a.chkExp, a.chkShops, a.chkBorder, a.btnApply, a.btnCheck, a.btnUninst} {
		enableCtrl(hw, en)
	}
}

func (a *guiApp) clearLog() {
	setCtrlText(a.edLog, "")
}

func (a *guiApp) appendLogUI(text string) {
	n, _, _ := procGetWindowTextLengthW.Call(a.edLog)
	procSendMessageW.Call(a.edLog, emSetSel, n, n)
	procSendMessageW.Call(a.edLog, emReplaceSel, 0, uintptr(unsafe.Pointer(u16p(text))))
	procSendMessageW.Call(a.edLog, emScrollCaret, 0, 0)
}

func (a *guiApp) postLog(line string) {
	a.logMu.Lock()
	a.logQueue = append(a.logQueue, line+"\r\n")
	a.logMu.Unlock()
	procPostMessageW.Call(a.hwnd, wmAppLog, 0, 0)
}

func (a *guiApp) flushLogs() {
	a.logMu.Lock()
	items := a.logQueue
	a.logQueue = nil
	a.logMu.Unlock()
	if len(items) > 0 {
		a.appendLogUI(strings.Join(items, ""))
	}
}

func (a *guiApp) refreshGameState(syncCheckboxes bool) {
	dir := strings.TrimSpace(getCtrlText(a.edPath))
	if !kbdata.IsGameDir(dir) {
		setCtrlText(a.lblStatus, "Папка игры не найдена — укажите папку, где лежит kb.exe")
		return
	}
	camps, hasRS := DetectCampaigns(dir)
	campStr := "базовая игра"
	if len(camps) > 0 {
		campStr = strings.Join(camps, ", ")
	}
	packNote := ""
	if a.packPath != "" {
		packNote = " • архив " + filepath.Base(a.packPath) + " найден"
	}
	sel, any := DetectInstalled(dir)
	setCtrlText(a.lblStatus, "Кампании: "+campStr+packNote)
	if syncCheckboxes {
		canRS := hasRS || a.packPath != ""
		if any {
			setChecked(a.chkRedSands, sel.RedSands)
			setChecked(a.chkUpgrade, sel.Upgrade)
			setChecked(a.chkExp, sel.CombatExp)
			setChecked(a.chkShops, sel.Shops)
			setChecked(a.chkBorder, sel.Borderless)
		} else {
			setChecked(a.chkRedSands, canRS)
			setChecked(a.chkUpgrade, true)
			setChecked(a.chkExp, canRS)
			setChecked(a.chkShops, true)
			setChecked(a.chkBorder, true)
		}
	}
}

func (a *guiApp) browseFolder() {
	var disp [syscall.MAX_PATH]uint16
	bi := browseInfoW{
		Owner:       a.hwnd,
		DisplayName: &disp[0],
		Title:       u16p("Выберите папку с King's Bounty: Crossworlds (где лежит kb.exe)"),
		Flags:       bifReturnOnlyFSDirs | bifNewDialogStyle | bifNoNewFolderButton,
	}
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return
	}
	defer procCoTaskMemFree.Call(pidl)
	var out [syscall.MAX_PATH]uint16
	r, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&out[0])))
	if r != 0 {
		setCtrlText(a.edPath, syscall.UTF16ToString(out[:]))
		a.refreshGameState(true)
	}
}

func (a *guiApp) startWorker(fn func(dir, backup, pack string, logFn func(string))) {
	if a.busy {
		return
	}
	dir := strings.TrimSpace(getCtrlText(a.edPath))
	if !kbdata.IsGameDir(dir) {
		procMessageBoxW.Call(a.hwnd,
			uintptr(unsafe.Pointer(u16p("В выбранной папке не найден файл kb.exe.\nУкажите папку установки King's Bounty: Crossworlds."))),
			uintptr(unsafe.Pointer(u16p("KBTweaks"))),
			mbIconWarning)
		return
	}
	a.clearLog()
	a.setBusy(true)
	backup := a.backupOverride
	pack := a.packPath
	go func() {
		fn(dir, backup, pack, a.postLog)
		procPostMessageW.Call(a.hwnd, wmAppDone, 0, 0)
	}()
}

func wndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeApp
	switch msg {
	case wmCtlColorStatic:
		if a != nil {
			procSetBkMode.Call(wp, transparentBk)
			if a.dimLabels[lp] {
				procSetTextColor.Call(wp, uintptr(0x00585858))
			}
			br, _, _ := procGetSysColorBrush.Call(colorBtnFace)
			return br
		}
	case wmCommand:
		id := uint16(wp & 0xFFFF)
		code := uint16((wp >> 16) & 0xFFFF)
		switch id {
		case idBtnBrowse:
			a.browseFolder()
		case idEditPath:
			if code == enChange && !a.busy {
				a.refreshGameState(false)
			}
		case idBtnApply:
			sel := Selection{
				RedSands:   isChecked(a.chkRedSands),
				Upgrade:    isChecked(a.chkUpgrade),
				CombatExp:  isChecked(a.chkExp),
				Shops:      isChecked(a.chkShops),
				Borderless: isChecked(a.chkBorder),
			}
			a.startWorker(func(dir, backup, pack string, logFn func(string)) {
				logFn(fmt.Sprintf("Применение для %s ...", dir))
				RunApply(dir, backup, pack, sel, logFn)
			})
		case idBtnCheck:
			a.startWorker(func(dir, _, pack string, logFn func(string)) {
				logFn(fmt.Sprintf("Проверка %s ...", dir))
				RunCheck(dir, pack, logFn)
			})
		case idBtnUninstall:
			ans, _, _ := procMessageBoxW.Call(
				hwnd,
				uintptr(unsafe.Pointer(u16p("Отключить «Красные пески» в app.ini, удалить все модули KBTweaks, убрать d3d9.dll и kbshops.exe и вернуть ~windowed 0 в game.ini?"))),
				uintptr(unsafe.Pointer(u16p("Откат KBTweaks"))),
				mbYesNo|mbIconQuestion,
			)
			if ans == idYes {
				a.startWorker(func(dir, backup, _ string, logFn func(string)) {
					logFn(fmt.Sprintf("Полный откат в %s ...", dir))
					RunUninstall(dir, backup, logFn)
				})
			}
		}
		return 0
	case wmAppLog:
		if a != nil {
			a.flushLogs()
		}
		return 0
	case wmAppDone:
		if a != nil {
			a.flushLogs()
			a.setBusy(false)
			a.refreshGameState(true)
		}
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func runGUI(initialGameDir, backupOverride, packPath string) int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	icc := initCommonControlsExStruct{Size: 8, ICC: 0x0000FFFF}
	procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

	hInst, _, _ := procGetModuleHandleW.Call(0)
	dpi := 96
	if dc, _, _ := procGetDC.Call(0); dc != 0 {
		if d, _, _ := procGetDeviceCaps.Call(dc, logPixelsY); d >= 96 {
			dpi = int(d)
		}
		procReleaseDC.Call(0, dc)
	}

	app := &guiApp{
		hInst:          hInst,
		dpi:            dpi,
		dimLabels:      map[uintptr]bool{},
		backupOverride: backupOverride,
		packPath:       packPath,
	}
	activeApp = app

	app.fontNormal = app.makeFont("Segoe UI", 9, 400)
	app.fontBold = app.makeFont("Segoe UI", 9, 600)
	app.fontMono = app.makeFont("Consolas", 8, 400)
	defer func() {
		procDeleteObject.Call(app.fontNormal)
		procDeleteObject.Call(app.fontBold)
		procDeleteObject.Call(app.fontMono)
	}()

	clsName := u16p("KBTweaksInstallerWnd")
	cur, _, _ := procLoadCursorW.Call(0, idcArrow)
	bg, _, _ := procGetSysColorBrush.Call(colorBtnFace)
	wc := wndClassExW{
		Size:       uint32(unsafe.Sizeof(wndClassExW{})),
		WndProc:    syscall.NewCallback(wndProc),
		Instance:   hInst,
		Cursor:     cur,
		Background: bg,
		ClassName:  clsName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	style := uint32(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox)
	rc := rectW{0, 0, app.s(640), app.s(572)}
	procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), uintptr(style), 0, 0)
	winW := rc.Right - rc.Left
	winH := rc.Bottom - rc.Top
	scrW, _, _ := procGetSystemMetrics.Call(smCxScreen)
	scrH, _, _ := procGetSystemMetrics.Call(smCyScreen)
	posX := (int32(scrW) - winW) / 2
	posY := (int32(scrH) - winH) / 2

	hw, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(u16p("Красные пески + KBTweaks — King's Bounty: Crossworlds"))),
		uintptr(style),
		uintptr(posX), uintptr(posY), uintptr(winW), uintptr(winH),
		0, 0, hInst, 0,
	)
	if hw == 0 {
		return 1
	}
	app.hwnd = hw

	// Row 1: Game path + Browse
	app.createCtrl(0, "STATIC", "Папка игры:", 0, 16, 17, 84, 20, 0, app.fontNormal)
	app.edPath = app.createCtrl(wsExClientEdg, "EDIT", initialGameDir, wsTabStop|esAutoHScroll, 102, 14, 432, 24, idEditPath, app.fontNormal)
	app.btnBrowse = app.createCtrl(0, "BUTTON", "Обзор...", wsTabStop|bsPushButton, 542, 13, 82, 26, idBtnBrowse, app.fontNormal)

	// Row 2: Detected campaigns & pack status
	app.lblStatus = app.createCtrl(0, "STATIC", "", 0, 16, 46, 608, 20, idLblStatus, app.fontNormal)
	app.dimLabels[app.lblStatus] = true

	// GroupBox: Modules
	app.createCtrl(0, "BUTTON", "Модули (отметьте нужные — снятые будут чисто отключены)", bsGroupBox, 16, 72, 608, 258, 0, app.fontNormal)

	addMod := func(y, id int, title, desc string) uintptr {
		cb := app.createCtrl(0, "BUTTON", title, wsTabStop|bsAutoCheckBox, 30, y, 580, 20, id, app.fontBold)
		dl := app.createCtrl(0, "STATIC", desc, 0, 48, y+20, 564, 18, 0, app.fontNormal)
		app.dimLabels[dl] = true
		return cb
	}
	rsDesc := "Прописывает запуск в app.ini, включает тени ландшафта и отдаление камеры (если рядом red_sands.zip — ставит мод)"
	if packPath != "" {
		rsDesc = "Ставит мод из " + filepath.Base(packPath) + ", прописывает запуск в app.ini, тени ландшафта и отдаление камеры"
	}
	app.chkRedSands = addMod(94, idChkRedSands, "Красные пески (адаптация под Steam + камера и тени)", rsDesc)
	app.chkUpgrade = addMod(140, idChkUpgrade, "Улучшения предметов",
		"Показывает бонусы следующего уровня улучшения в подсказке предмета (все кампании, только Lua)")
	app.chkExp = addMod(186, idChkExp, "Опыт отряда в бою",
		"Точный расчёт опыта отряда и Дракончика при наведении в бою (Красные пески, только Lua)")
	app.chkShops = addMod(232, idChkShops, "Магазины на карте острова",
		"Показывает ассортимент в подсказках зданий на карте, обновляется после сохранения (Lua + d3d9.dll)")
	app.chkBorder = addMod(278, idChkBorder, "Полноэкранный режим без рамок (Borderless)",
		"Окно на весь экран без рамок, быстрый Alt+Tab, ставит ~windowed 1 в game.ini (d3d9.dll)")

	hintLbl := app.createCtrl(0, "STATIC", "Бэкап оригиналов создаётся автоматически в kbtweak_backup. Повторный запуск после обновы Steam безопасен.", 0, 16, 338, 608, 18, 0, app.fontNormal)
	app.dimLabels[hintLbl] = true

	// Action buttons
	app.btnApply = app.createCtrl(0, "BUTTON", "Применить", wsTabStop|bsDefPushButton, 16, 364, 150, 30, idBtnApply, app.fontBold)
	app.btnCheck = app.createCtrl(0, "BUTTON", "Проверить", wsTabStop|bsPushButton, 176, 364, 115, 30, idBtnCheck, app.fontNormal)
	app.btnUninst = app.createCtrl(0, "BUTTON", "Откатить всё", wsTabStop|bsPushButton, 494, 364, 130, 30, idBtnUninstall, app.fontNormal)

	// Log output
	app.edLog = app.createCtrl(wsExClientEdg, "EDIT", "", wsVScroll|esMultiline|esReadOnly|esAutoVScroll, 16, 404, 608, 152, idEditLog, app.fontMono)

	app.refreshGameState(true)
	app.appendLogUI("Выберите нужные модули и нажмите «Применить», либо «Проверить» для диагностики.\r\n")

	procShowWindow.Call(hw, swShow)
	procUpdateWindow.Call(hw)

	var m msgW
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		dlg, _, _ := procIsDialogMessageW.Call(hw, uintptr(unsafe.Pointer(&m)))
		if dlg == 0 {
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
	return 0
}
