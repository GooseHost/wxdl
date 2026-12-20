//go:build !windows

package batch

import "syscall"

// freeMB 返回输出目录所在文件系统的可用空间（MiB）；取不到时返回 -1。
func freeMB(path string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return -1
	}
	return int64(uint64(st.Bavail) * uint64(st.Bsize) / (1024 * 1024))
}
