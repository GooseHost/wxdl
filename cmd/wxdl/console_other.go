//go:build !windows
// +build !windows

package main

// 非 Windows 终端由用户或终端模拟器自行控制宽度，不做额外调整。
func ensureConsoleWidth(int) {}
