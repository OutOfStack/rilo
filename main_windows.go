package main

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
)

func init() {
	systemDark = w32.IsCurrentlyDarkMode
	windowProc = func(hwnd uintptr, msg uint32, wParam, _ uintptr) (uintptr, bool) {
		if msg == w32.WM_SIZE && wParam != w32.SIZE_MINIMIZED {
			updateWindowMenu(hwnd, wParam == w32.SIZE_MAXIMIZED)
		}
		return 0, false
	}
}

// updateWindowMenu enables the items of the window menu that fit the window's new state.
// WebView2 opens that menu itself on a right click in the header and does not update it first.
func updateWindowMenu(hwnd uintptr, maximized bool) {
	menu := w32.GetSystemMenu(hwnd, false)
	for item, enabled := range map[uint32]bool{
		w32.SC_RESTORE:  maximized,
		w32.SC_MOVE:     !maximized,
		w32.SC_SIZE:     !maximized,
		w32.SC_MAXIMIZE: !maximized,
	} {
		info := w32.MENUITEMINFO{FMask: w32.MIIM_STATE, FState: w32.MFS_ENABLED}
		info.CbSize = uint32(unsafe.Sizeof(info))
		if !enabled {
			info.FState = w32.MFS_GRAYED
		}
		w32.SetMenuItemInfo(menu, item, false, &info)
	}
}
