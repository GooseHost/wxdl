//go:build windows
// +build windows

package main

import (
	"syscall"
	"unsafe"
)

type winCoord struct{ X, Y int16 }

type winSmallRect struct{ Left, Top, Right, Bottom int16 }

type winConsoleScreenBufferInfo struct {
	Size              winCoord
	CursorPosition    winCoord
	Attributes        uint16
	Window            winSmallRect
	MaximumWindowSize winCoord
}

// ensureConsoleWidth 把控制台的可见列数调到不少于 need：
// 先扩缓冲区宽度，再把窗口右边界推到 need-1 列。窗口被拖窄、缓冲区过窄
// 导致的水平滚动条会随之消失，字符画不需要改一个字符。
// 仅用系统自带动态库，任何一步失败都静默，不影响主流程。
func ensureConsoleWidth(need int) {
	k := syscall.NewLazyDLL("kernel32.dll")
	getStd := k.NewProc("GetStdHandle")
	getInfo := k.NewProc("GetConsoleScreenBufferInfo")
	setBuf := k.NewProc("SetConsoleScreenBufferSize")
	setWin := k.NewProc("SetConsoleWindowInfo")

	h, _, _ := getStd.Call(^uintptr(10)) // STD_OUTPUT_HANDLE = -11
	if h == 0 || h == ^uintptr(0) {
		return
	}
	var info winConsoleScreenBufferInfo
	r, _, _ := getInfo.Call(h, uintptr(unsafe.Pointer(&info)))
	if r == 0 { // 输出被重定向到管道/文件，不是真控制台
		return
	}
	if int(info.Window.Right-info.Window.Left+1) >= need {
		return
	}

	x := int16(need)
	if info.Size.X > x {
		x = info.Size.X
	}
	size := uintptr(uint32(uint16(x)) | uint32(uint16(info.Size.Y))<<16)
	setBuf.Call(h, size)

	w := info.Window
	w.Left = 0 // 绝对坐标，顺带把横向滚动位置归零
	w.Right = int16(need) - 1
	if w.Right >= x {
		w.Right = x - 1
	}
	setWin.Call(h, 1, uintptr(unsafe.Pointer(&w)))
}
