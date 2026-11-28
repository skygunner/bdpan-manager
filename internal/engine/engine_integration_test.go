// engine_integration_test.go —— 用 fakebpan.sh（BaiduPCS-Go 仿真器）跑通引擎全链路：
// 首轮全量 / skip 复用 / 类型筛选 / 勾选 / 优先+抢占 / 运行中刷新源 / 失败重试 /
// 暂停恢复 / 取消续跑 / 镜像清理 / RefreshOnly。
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var stagingPathRe = regexp.MustCompile(`/apps/it/run-\d{8}-\d{6}/`)

// fakeEnv 一个自包含的仿真环境
type fakeEnv struct {
	t        *testing.T
	root     string // 网盘根
	share    string // 分享源内容
	local    string // 本地保存目录
	stateDir string
	lockDir  string
	logFile  string
	order    string
	hits     string
	cwd      string

	mu    sync.Mutex
	prefs Prefs
}

func newFakeEnv(t *testing.T) *fakeEnv {
	t.Helper()
	base := t.TempDir()
	e := &fakeEnv{
		t: t, root: filepath.Join(base, "root"), share: filepath.Join(base, "share"),
		local: filepath.Join(base, "local"), stateDir: filepath.Join(base, "state"),
		lockDir: filepath.Join(base, "lock"), logFile: filepath.Join(base, "task.log"),
		order: filepath.Join(base, "order"), hits: filepath.Join(base, "hits"),
		cwd: filepath.Join(base, "cwd"),
	}
	for _, d := range []string{e.root, e.share, e.local, e.stateDir, e.lockDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FAKE_ROOT", e.root)
	t.Setenv("FAKE_SHARE_DIR", e.share)
	t.Setenv("FAKE_CWD_FILE", e.cwd)
	t.Setenv("FAKE_ORDER_FILE", e.order)
	t.Setenv("FAKE_HITS_FILE", e.hits)
	t.Setenv("FAKE_STEP_MS", "60")
	t.Setenv("FAKE_STEPS", "10")
	os.WriteFile(e.cwd, []byte("/"), 0o644)
	return e
}

// mkShare 在分享源里放文件（content 为空则写随机字节）
func (e *fakeEnv) mkShare(rel, content string) {
	e.t.Helper()
	p := filepath.Join(e.share, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	data := content
	if data == "" {
		data = strings.Repeat(fmt.Sprintf("%s:", filepath.Base(rel)), 200)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *fakeEnv) rmShare(rel string) {
	e.t.Helper()
	_ = os.RemoveAll(filepath.Join(e.share, rel))
}

func (e *fakeEnv) cfg(refreshOnly bool) Config {
	return Config{
		TaskID: "itest01", Name: "集成测试", ShareURL: "https://pan.baidu.com/s/fake?pwd=1234",
		LocalDir: e.local, StagingRoot: "/apps/it", StateDir: e.stateDir,
		LogFile: e.logFile, LockDir: e.lockDir,
		BPanPath: "./testdata/fakebpan.sh", Notify: false, RefreshOnly: refreshOnly,
		GetPrefs: func() Prefs {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.prefs
		},
	}
}

func (e *fakeEnv) run(ctx context.Context, refreshOnly bool) int {
	e.t.Helper()
	return Run(ctx, e.cfg(refreshOnly))
}

func (e *fakeEnv) setPrefs(p Prefs) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prefs = p
}

func (e *fakeEnv) orderList() []string {
	e.t.Helper()
	b, err := os.ReadFile(e.order)
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			l = stagingPathRe.ReplaceAllString(l, "")
			out = append(out, l)
		}
	}
	return out
}

func (e *fakeEnv) hitsOf(prefix string) int {
	b, _ := os.ReadFile(e.hits)
	n := 0
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func (e *fakeEnv) queue() *Queue {
	q, err := LoadQueue(e.stateDir, "itest01")
	if err != nil {
		e.t.Fatal(err)
	}
	return q
}

func (e *fakeEnv) statePhase() string {
	b, err := os.ReadFile(filepath.Join(e.stateDir, "task-itest01.json"))
	if err != nil {
		return ""
	}
	var st struct {
		Phase string `json:"phase"`
	}
	_ = json.Unmarshal(b, &st)
	return st.Phase
}

func (e *fakeEnv) localExists(rel string) bool {
	_, err := os.Stat(filepath.Join(e.local, rel))
	return err == nil
}

func waitUntil(t *testing.T, timeout time.Duration, name string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(80 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", name)
}

// ---------- 场景 ----------

func TestIntegrationFullRound(t *testing.T) {
	e := newFakeEnv(t)
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("a.txt", "alpha")
	e.mkShare("dir/b.bin", "")
	e.mkShare("dir/sub/c.zip", "")

	rc := e.run(context.Background(), false)
	if rc != 0 {
		t.Fatalf("rc=%d, 日志:\n%s", rc, readLog(e))
	}
	for _, f := range []string{"a.txt", "dir/b.bin", "dir/sub/c.zip"} {
		if !e.localExists(f) {
			t.Errorf("本地缺少 %s", f)
		}
	}
	q := e.queue()
	if q.Entry("a.txt").Status != StatusDone || q.Entry("dir/sub/c.zip").Status != StatusDone {
		t.Fatalf("队列状态: %+v", q.Files)
	}
	if got := e.orderList(); len(got) != 3 {
		t.Fatalf("下载顺序 %v", got)
	}
	// staging 已清理
	if n := len(e.queue().Stagings); n != 0 {
		t.Fatalf("staging 未清理: %v", q.Stagings)
	}
}

func TestIntegrationSkipExisting(t *testing.T) {
	e := newFakeEnv(t)
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("a.txt", "alpha")
	e.mkShare("b.txt", "beta")
	// a.txt 本地已存在同名文件
	os.MkdirAll(e.local, 0o755)
	os.WriteFile(filepath.Join(e.local, "a.txt"), []byte("local-alpha"), 0o644)

	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	if got := e.orderList(); len(got) != 1 || got[0] != "b.txt" {
		t.Fatalf("skip 策略应只下载 b.txt, got %v", got)
	}
	if q := e.queue(); q.Entry("a.txt").Status != StatusDone {
		t.Fatalf("a.txt 应 done（本地已有）: %s", q.Entry("a.txt").Status)
	}
	// 本地内容不被覆盖
	b, _ := os.ReadFile(filepath.Join(e.local, "a.txt"))
	if string(b) != "local-alpha" {
		t.Fatal("skip 模式不应覆盖本地已有文件")
	}
}

func TestIntegrationTypeFilter(t *testing.T) {
	e := newFakeEnv(t)
	e.setPrefs(Prefs{OverwriteMode: "skip", IncludeExt: []string{"zip"}})
	e.mkShare("a.txt", "")
	e.mkShare("dir/b.bin", "")
	e.mkShare("dir/c.zip", "")

	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	q := e.queue()
	if q.Entry("a.txt").Status != StatusFiltered || q.Entry("dir/b.bin").Status != StatusFiltered {
		t.Fatalf("非 zip 应被过滤: %s %s", q.Entry("a.txt").Status, q.Entry("dir/b.bin").Status)
	}
	if q.Entry("dir/c.zip").Status != StatusDone || !e.localExists("dir/c.zip") {
		t.Fatal("zip 应已下载")
	}
	// 过滤掉后列表里仍可见（filtered 状态）
	if got := e.orderList(); len(got) != 1 || got[0] != "dir/c.zip" {
		t.Fatalf("下载顺序 %v", got)
	}
}

func TestIntegrationDeselect(t *testing.T) {
	e := newFakeEnv(t)
	e.setPrefs(Prefs{OverwriteMode: "skip", Deselected: []string{"dir"}})
	e.mkShare("a.txt", "")
	e.mkShare("dir/b.txt", "")

	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d", rc)
	}
	q := e.queue()
	if q.Entry("a.txt").Status != StatusDone {
		t.Fatalf("a.txt 应下载: %s", q.Entry("a.txt").Status)
	}
	if q.Entry("dir/b.txt").Status != StatusPending {
		t.Fatalf("未勾选目录下文件应保持 pending: %s", q.Entry("dir/b.txt").Status)
	}
	if e.localExists("dir/b.txt") {
		t.Fatal("未勾选文件不应下载")
	}
}

func TestIntegrationPriorityPreempt(t *testing.T) {
	e := newFakeEnv(t)
	t.Setenv("FAKE_STEPS", "60") // 每文件 ~3.6s，给抢占留窗口
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("x1.bin", "")
	e.mkShare("x2.bin", "")
	e.mkShare("x3.bin", "")

	var rc int
	done := make(chan struct{})
	go func() { rc = e.run(context.Background(), false); close(done) }()

	// 等 x1 开始下载
	waitUntil(t, 10*time.Second, "x1 进入 active", func() bool {
		q := e.queue()
		return q.Entry("x1.bin") != nil && q.Entry("x1.bin").Status == StatusActive
	})
	// 中途抢占式优先 x3
	if err := AppendCtl(e.stateDir, "itest01", CtlOp{Op: CtlPrioritize, Paths: []string{"x3.bin"}, Preempt: true}); err != nil {
		t.Fatal(err)
	}
	<-done
	if rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	got := e.orderList()
	if len(got) != 3 || got[0] != "x3.bin" {
		t.Fatalf("x3 应最先完成, got %v", got)
	}
	q := e.queue()
	for _, f := range q.Files {
		if f.Status != StatusDone {
			t.Fatalf("%s 状态 %s", f.Path, f.Status)
		}
	}
	if q.Entry("x3.bin").Prio == 0 {
		t.Fatal("x3 应带优先标记")
	}
}

func TestIntegrationRefreshMidRun(t *testing.T) {
	e := newFakeEnv(t)
	t.Setenv("FAKE_STEPS", "40")
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("m1.bin", "")

	var rc int
	done := make(chan struct{})
	go func() { rc = e.run(context.Background(), false); close(done) }()

	waitUntil(t, 10*time.Second, "m1 开始", func() bool {
		q := e.queue()
		return q.Entry("m1.bin") != nil && q.Entry("m1.bin").Status == StatusActive
	})
	// 源头新增两个文件（源头每天加新文件的场景），运行中刷新
	e.mkShare("m2.txt", "new2")
	e.mkShare("m3.zip", "new3")
	if err := AppendCtl(e.stateDir, "itest01", CtlOp{Op: CtlRefresh}); err != nil {
		t.Fatal(err)
	}
	<-done
	if rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	for _, f := range []string{"m1.bin", "m2.txt", "m3.zip"} {
		if !e.localExists(f) {
			t.Errorf("缺少 %s", f)
		}
		if e.queue().Entry(f).Status != StatusDone {
			t.Errorf("%s 状态 %s", f, e.queue().Entry(f).Status)
		}
	}
	if n := e.hitsOf("transfer"); n != 2 {
		t.Fatalf("运行中刷新应触发第二次 transfer, got %d", n)
	}
}

func TestIntegrationRefreshOnlyThenRun(t *testing.T) {
	e := newFakeEnv(t)
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("f1.txt", "")
	e.mkShare("f2.txt", "")

	if rc := e.run(context.Background(), true); rc != 0 { // RefreshOnly
		t.Fatalf("refresh rc=%d 日志:\n%s", rc, readLog(e))
	}
	q := e.queue()
	if q.Entry("f1.txt").Status != StatusPending || len(e.orderList()) != 0 {
		t.Fatalf("refresh 后应 pending 且未下载: %+v %v", q.Files, e.orderList())
	}
	// 正式跑：每轮启动也先刷新清单（上游可能随时新增），然后下载
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	if n := e.hitsOf("transfer"); n != 2 {
		t.Fatalf("正式跑也应先刷新（共两次 transfer）, got %d", n)
	}
	if len(e.orderList()) != 2 {
		t.Fatalf("应下载两个文件: %v", e.orderList())
	}
}

func TestIntegrationFailureAndRetry(t *testing.T) {
	e := newFakeEnv(t)
	flag := filepath.Join(e.stateDir, "failflag")
	os.WriteFile(flag, []byte("1"), 0o644)
	t.Setenv("FAKE_FAIL_FLAG", flag)
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("good.txt", "")
	e.mkShare("bad_FAIL.bin", "")

	if rc := e.run(context.Background(), false); rc != 1 {
		t.Fatalf("有失败应 rc=1, got %d 日志:\n%s", rc, readLog(e))
	}
	q := e.queue()
	if q.Entry("good.txt").Status != StatusDone || !e.localExists("good.txt") {
		t.Fatal("good.txt 应正常完成")
	}
	if q.Entry("bad_FAIL.bin").Status != StatusFailed {
		t.Fatalf("bad 应 failed: %s", q.Entry("bad_FAIL.bin").Status)
	}
	// 去掉失败开关，重试（引擎空闲：直接改队列）+ 再跑一轮
	os.Remove(flag)
	q2 := e.queue()
	q2.RetryFailed(nil)
	if err := q2.Save(e.stateDir); err != nil {
		t.Fatal(err)
	}
	// 清理 local 里 good 已存在 → skip；bad 重新下载
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("retry rc=%d 日志:\n%s", rc, readLog(e))
	}
	if !e.localExists("bad_FAIL.bin") || e.queue().Entry("bad_FAIL.bin").Status != StatusDone {
		t.Fatal("重试后 bad 应完成")
	}
}

func TestIntegrationPauseResume(t *testing.T) {
	e := newFakeEnv(t)
	t.Setenv("FAKE_STEPS", "50")
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("p1.bin", "")
	e.mkShare("p2.bin", "")

	var rc int
	done := make(chan struct{})
	go func() { rc = e.run(context.Background(), false); close(done) }()
	waitUntil(t, 10*time.Second, "p1 active", func() bool {
		q := e.queue()
		return q.Entry("p1.bin") != nil && q.Entry("p1.bin").Status == StatusActive
	})
	if err := AppendCtl(e.stateDir, "itest01", CtlOp{Op: CtlPause}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 10*time.Second, "进入 paused", func() bool { return e.statePhase() == "paused" })
	// 暂停期间不该继续下载
	time.Sleep(700 * time.Millisecond)
	if e.statePhase() != "paused" {
		t.Fatalf("应仍处于 paused, got %s", e.statePhase())
	}
	if err := AppendCtl(e.stateDir, "itest01", CtlOp{Op: CtlResume}); err != nil {
		t.Fatal(err)
	}
	<-done
	if rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	q := e.queue()
	if q.Entry("p1.bin").Status != StatusDone || q.Entry("p2.bin").Status != StatusDone {
		t.Fatalf("恢复后应全部完成: %+v", q.Files)
	}
}

func TestIntegrationCancelAndResume(t *testing.T) {
	e := newFakeEnv(t)
	t.Setenv("FAKE_STEPS", "50")
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("r1.bin", "")
	e.mkShare("r2.bin", "")

	ctx, cancel := context.WithCancel(context.Background())
	var rc int
	done := make(chan struct{})
	go func() { rc = e.run(ctx, false); close(done) }()
	waitUntil(t, 10*time.Second, "r1 完成", func() bool {
		q := e.queue()
		return q.Entry("r1.bin") != nil && q.Entry("r1.bin").Status == StatusDone
	})
	cancel() // r2 下载中途取消（模拟 systemd stop / 引擎被杀）
	<-done
	// 主动停止属于正常结束：退出码 0（否则 systemd 记 exit-code、GUI 显示"上次失败"）
	if rc != 0 {
		t.Fatalf("取消应 rc=0（优雅退出）, got %d", rc)
	}
	q := e.queue()
	if q.Entry("r2.bin").Status != StatusPending {
		t.Fatalf("r2 应回 pending: %s", q.Entry("r2.bin").Status)
	}
	// 再跑一轮：启动时先刷新清单（第二次 transfer），r2 续传完成
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	if n := e.hitsOf("transfer"); n != 2 {
		t.Fatalf("恢复旧队列也要先刷新, got %d", n)
	}
	if !e.localExists("r2.bin") {
		t.Fatal("r2 应完成")
	}
}

func TestIntegrationMirrorDelete(t *testing.T) {
	e := newFakeEnv(t)
	e.setPrefs(Prefs{OverwriteMode: "size", DeleteLocal: true})
	e.mkShare("d1.txt", "keep")
	e.mkShare("d2.txt", "gone")
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	// 源头删掉 d2 → 刷新 + 下一轮镜像清理
	e.rmShare("d2.txt")
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	if e.localExists("d2.txt") {
		t.Fatal("镜像模式应删除本地多余的 d2.txt")
	}
	if !e.localExists("d1.txt") {
		t.Fatal("d1.txt 不应被删")
	}
	if e.queue().Entry("d2.txt").Status != StatusRemoved {
		t.Fatalf("d2 应 removed: %s", e.queue().Entry("d2.txt").Status)
	}
}

// TestIntegrationMirrorSkippedWhenListingFails 子树列举失败（风控/会话过期）时清单
// 不完整，绝不能据此做镜像删除——否则本地好文件会被永久删掉。
func TestIntegrationMirrorSkippedWhenListingFails(t *testing.T) {
	e := newFakeEnv(t)
	e.setPrefs(Prefs{OverwriteMode: "size", DeleteLocal: true})
	e.mkShare("keep.txt", "keep")
	e.mkShare("dir/sub.txt", "sub")
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	if !e.localExists("dir/sub.txt") {
		t.Fatal("前置条件：dir/sub.txt 应已下载")
	}

	// 第二轮：dir 的 ls 失败（真实工具退出码仍为 0、输出无表头）
	t.Setenv("FAKE_LS_FAIL_MATCH", "/dir")
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	if !e.localExists("dir/sub.txt") {
		t.Fatal("列举失败时不应镜像删除本地文件")
	}
	if !e.localExists("keep.txt") {
		t.Fatal("keep.txt 不应被删")
	}
	if log := readLog(e); !strings.Contains(log, "跳过镜像清理") {
		t.Fatalf("应记录跳过镜像清理的原因, 日志:\n%s", log)
	}
}

// TestIntegrationMissingRemoteNotMarkedDone 远端路径不存在时 BaiduPCS-Go 退出码 0、
// 无成败标记、只打"下载结束, 数据总量: 0B"——必须以本地结果兜底判成失败，不能标 done。
func TestIntegrationMissingRemoteNotMarkedDone(t *testing.T) {
	e := newFakeEnv(t)
	t.Setenv("FAKE_D_NOOP_MATCH", "ghost")
	e.setPrefs(Prefs{OverwriteMode: "skip"})
	e.mkShare("ghost.bin", "")

	if rc := e.run(context.Background(), false); rc != 1 {
		t.Fatalf("无文件落地应 rc=1, got %d 日志:\n%s", rc, readLog(e))
	}
	q := e.queue()
	if st := q.Entry("ghost.bin").Status; st != StatusFailed {
		t.Fatalf("应标 failed, got %s", st)
	}
	if e.localExists("ghost.bin") {
		t.Fatal("不应产生本地文件")
	}
	if msg := q.Entry("ghost.bin").Error; !strings.Contains(msg, "本地文件") {
		t.Fatalf("失败原因应说明未生成本地文件, got %q", msg)
	}
}

func TestIntegrationUnselectedStillRefreshes(t *testing.T) {
	// 场景：用户永久取消勾选某文件后，定时运行仍要刷新清单捕获源头新增
	e := newFakeEnv(t)
	e.setPrefs(Prefs{OverwriteMode: "skip", Deselected: []string{"hold.bin"}})
	e.mkShare("hold.bin", "")
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	q := e.queue()
	if q.Entry("hold.bin").Status != StatusPending {
		t.Fatalf("未勾选文件应保持 pending: %s", q.Entry("hold.bin").Status)
	}
	// 源头新增 new.txt，再跑一轮：应重新转存并入队下载
	e.mkShare("new.txt", "n")
	if rc := e.run(context.Background(), false); rc != 0 {
		t.Fatalf("rc=%d 日志:\n%s", rc, readLog(e))
	}
	if n := e.hitsOf("transfer"); n != 2 {
		t.Fatalf("第二轮应重新转存（未勾选残留不阻塞刷新）, got %d", n)
	}
	if !e.localExists("new.txt") {
		t.Fatal("new.txt 应被下载")
	}
	if e.localExists("hold.bin") {
		t.Fatal("未勾选文件不应下载")
	}
}

func readLog(e *fakeEnv) string {
	b, _ := os.ReadFile(e.logFile)
	return string(b)
}
