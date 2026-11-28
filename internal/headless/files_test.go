package headless

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/store"
)

// newTestApp 在临时 XDG 目录里构造带一个任务和一份队列的 App
func newTestApp(t *testing.T) *App {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "run"))
	_ = os.MkdirAll(filepath.Join(base, "config"), 0o755)

	app, err := New()
	if err != nil {
		t.Fatal(err)
	}
	task := store.Task{
		ID: "t1000001", Name: "测试任务", ShareURL: "https://pan.baidu.com/s/x?pwd=1",
		LocalDir: filepath.Join(base, "local"), StagingRoot: "/apps/it",
		Schedule: "*:0/30", OverwriteMode: "skip", Enabled: true,
		LogFile: filepath.Join(base, "t.log"),
	}
	if err := app.store.UpsertTask(task); err != nil {
		t.Fatal(err)
	}
	q := &engine.Queue{TaskID: task.ID}
	mk := func(path, status string, size int64, seq int64) *engine.FileEntry {
		return &engine.FileEntry{Path: path, Status: status, Size: size, SizeH: "1.00KB",
			Staging: "/apps/it/run-1", Seq: seq}
	}
	q.Files = []*engine.FileEntry{
		mk("done.txt", engine.StatusDone, 1024, 0),
		mk("dir/pending.zip", engine.StatusPending, 2048, 1),
		mk("dir/active.rar", engine.StatusActive, 4096, 2),
		mk("dir/failed.exe", engine.StatusFailed, 8192, 3),
	}
	if err := q.Save(app.paths.StateDir); err != nil {
		t.Fatal(err)
	}
	return app
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	return buf.String()
}

func TestPickTask(t *testing.T) {
	app := newTestApp(t)
	if _, err := pickTask(app, "t1000001"); err != nil {
		t.Fatal(err)
	}
	if _, err := pickTask(app, "测试任务"); err != nil {
		t.Fatal(err)
	}
	if _, err := pickTask(app, "测试"); err != nil {
		t.Fatal(err)
	}
	if _, err := pickTask(app, "不存在"); err == nil {
		t.Fatal("应报错")
	}
}

func TestCmdFilesTree(t *testing.T) {
	app := newTestApp(t)
	out := captureStdout(t, func() { cmdFiles(app, []string{"--task", "t1000001"}) })
	for _, want := range []string{"done.txt", "dir/", "✓1 完成", "⇣1 传输中", "·1 待同步", "✗1 失败"} {
		if !strings.Contains(out, want) {
			t.Errorf("输出缺少 %q:\n%s", want, out)
		}
	}
}

func TestCmdFilesFlatStatus(t *testing.T) {
	app := newTestApp(t)
	out := captureStdout(t, func() { cmdFiles(app, []string{"--task", "t1000001", "--flat", "--status", "pending"}) })
	if !strings.Contains(out, "dir/pending.zip") {
		t.Fatalf("flat 视图缺少 pending 文件:\n%s", out)
	}
	if strings.Contains(out, "done.txt") {
		t.Fatal("status 过滤失效")
	}
}

func TestCmdPrioIdle(t *testing.T) {
	app := newTestApp(t)
	code := capture2(func() int { return cmdPrio(app, []string{"--task", "t1000001", "--paths", "dir/pending.zip"}) })
	if code != 0 {
		t.Fatal("rc!=", code)
	}
	q, _ := engine.LoadQueue(app.paths.StateDir, "t1000001")
	if q.Entry("dir/pending.zip").Prio == 0 {
		t.Fatal("优先级未写入队列")
	}
	capture2(func() int { return cmdPrio(app, []string{"--task", "t1000001", "--clear"}) })
	q, _ = engine.LoadQueue(app.paths.StateDir, "t1000001")
	if q.Entry("dir/pending.zip").Prio != 0 {
		t.Fatal("清空优先级失败")
	}
}

func capture2(fn func() int) int { return fn() }

func TestCmdSelectToggle(t *testing.T) {
	app := newTestApp(t)
	if c := cmdSelect(app, []string{"--task", "t1000001", "--paths", "dir"}); c != 0 {
		t.Fatal("rc", c)
	}
	tk, _ := app.store.Task("t1000001")
	if len(tk.Deselected) != 1 || tk.Deselected[0] != "dir" {
		t.Fatalf("偏好未保存: %v", tk.Deselected)
	}
	// 勾选回来
	if c := cmdSelect(app, []string{"--task", "t1000001", "--paths", "dir", "--on"}); c != 0 {
		t.Fatal("rc", c)
	}
	tk, _ = app.store.Task("t1000001")
	if len(tk.Deselected) != 0 {
		t.Fatalf("应清空未勾选: %v", tk.Deselected)
	}
}

func TestCmdFilterReapply(t *testing.T) {
	app := newTestApp(t)
	if c := cmdFilter(app, []string{"--task", "t1000001", "--include", "zip,rar"}); c != 0 {
		t.Fatal("rc", c)
	}
	tk, _ := app.store.Task("t1000001")
	if len(tk.IncludeExt) != 2 {
		t.Fatalf("include 未保存: %v", tk.IncludeExt)
	}
	q, _ := engine.LoadQueue(app.paths.StateDir, "t1000001")
	if q.Entry("done.txt").Status != engine.StatusFiltered {
		t.Fatalf("非 zip/rar 应被过滤: %s", q.Entry("done.txt").Status)
	}
	if q.Entry("dir/pending.zip").Status != engine.StatusPending {
		t.Fatal("zip 不应被过滤")
	}
	// 清空筛选恢复
	if c := cmdFilter(app, []string{"--task", "t1000001", "--clear"}); c != 0 {
		t.Fatal("rc", c)
	}
	q, _ = engine.LoadQueue(app.paths.StateDir, "t1000001")
	if q.Entry("done.txt").Status != engine.StatusDone {
		t.Fatalf("清空筛选后应恢复 done: %s", q.Entry("done.txt").Status)
	}
}

func TestCmdPauseNotRunning(t *testing.T) {
	app := newTestApp(t)
	out := captureStdout(t, func() { cmdPauseResume(app, []string{"--task", "t1000001"}, "pause") })
	if !strings.Contains(out, "未在运行") {
		t.Fatalf("空闲任务应提示未运行: %q", out)
	}
}
