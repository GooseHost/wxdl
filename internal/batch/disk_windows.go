//go:build windows

package batch

// Windows 下不做磁盘下限检查（不影响主流程）。
func freeMB(path string) int64 { return -1 }
