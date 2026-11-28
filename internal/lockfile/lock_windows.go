//go:build windows

package lockfile

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Try 非阻塞获取排他锁（LockFileEx + FAIL_IMMEDIATELY）；ok=false 表示已被持有
func Try(path string) (*Guard, bool, error) {
	f, err := open(path)
	if err != nil {
		return nil, false, err
	}
	h := windows.Handle(f.Fd())
	ol := new(windows.Overlapped)
	if err := windows.LockFileEx(h,
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, ol); err != nil {
		f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &Guard{release: func() {
		_ = windows.UnlockFileEx(h, 0, 1, 0, ol)
		_ = f.Close()
	}}, true, nil
}

// Held 锁是否正被某进程持有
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
