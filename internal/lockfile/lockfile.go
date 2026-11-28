// Package lockfile 跨平台排他文件锁：Linux/macOS 用 flock，Windows 用 LockFileEx。
// 引擎（防同任务并行）与 GUI/CLI（探测运行状态 + 空闲改队列）共用。
package lockfile

import (
	"os"
	"path/filepath"
)

// Guard 持有期间独占该锁；用完必须 Release
type Guard struct {
	release func()
}

// Release 释放锁（幂等）
func (g *Guard) Release() {
	if g != nil && g.release != nil {
		g.release()
		g.release = nil
	}
}

func dirOf(p string) string { return filepath.Dir(p) }

func open(path string) (*os.File, error) {
	_ = os.MkdirAll(dirOf(path), 0o755)
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
}
