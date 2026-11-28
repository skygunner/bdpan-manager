//go:build !windows

package lockfile

import (
	"syscall"
)

// Try 非阻塞获取排他锁；ok=false 表示已被其他进程持有
func Try(path string) (*Guard, bool, error) {
	f, err := open(path)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, false, nil
	}
	fd := f.Fd()
	return &Guard{release: func() {
		_ = syscall.Flock(int(fd), syscall.LOCK_UN)
		_ = f.Close()
	}}, true, nil
}

// Held 锁是否正被某进程持有（探测，不获取）
func Held(path string) bool {
	g, ok, err := Try(path)
	if err != nil {
		return false
	}
	if ok {
		g.Release()
		return false
	}
	return true
}
