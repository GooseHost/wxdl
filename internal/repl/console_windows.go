//go:build windows

package repl

import "syscall"

// Windows 控制台默认用本地代码页，这里用标准库 syscall 调 kernel32 切成 UTF-8，
// 不引入任何第三方依赖；重定向到文件或管道时该调用无副作用。
func init() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	kernel32.NewProc("SetConsoleOutputCP").Call(65001)
	kernel32.NewProc("SetConsoleCP").Call(65001)
}
