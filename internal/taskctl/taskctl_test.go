package taskctl

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// TestRunningDetectsEngineLock 控制指令是否走 ctl 通道取决于任务 flock：
// 不管同步是 systemd、cron、Docker 还是手工起的，只要引擎在跑就必须识别出来，
// 否则 CLI/GUI 会直接改队列，被引擎下次保存覆盖。
func TestRunningDetectsEngineLock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir) // deploy.LockFile 与引擎用同一路径
	id := "abcd1234"

	if Running(id) {
		t.Fatal("没有进程持锁时应判空闲")
	}

	// 模拟引擎持锁（同一个文件、同样的 flock 语义）
	f, err := os.OpenFile(filepath.Join(dir, "bdpan-sync-"+id+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if !Running(id) {
		t.Fatal("引擎持锁时应判运行中")
	}

	// 放锁后恢复空闲
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if Running(id) {
		t.Fatal("放锁后应判空闲")
	}
}
