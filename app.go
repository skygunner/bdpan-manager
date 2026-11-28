package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"bdpanmanager/internal/bpcs"
	"bdpanmanager/internal/deploy"
	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/store"
	"bdpanmanager/internal/sysd"
	"runtime"
)

type App struct {
	ctx        context.Context
	mu         sync.Mutex
	store      *store.Store
	paths      deploy.Paths
	ver        string
	queueCache map[string]queueCacheEnt // 任务 id → 队列摘要缓存（按文件 mtime+size 失效）
}

type queueCacheEnt struct {
	mod   time.Time
	size  int64
	stats engine.Stats
}

func NewApp(ver string) *App {
	return &App{ver: ver, paths: deploy.NewPaths(), queueCache: map[string]queueCacheEnt{}}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	st, err := store.Open()
	if err == nil {
		a.store = st
	} else {
		wruntime.LogError(a.ctx, "store open: "+err.Error())
		a.store = store.NewEmpty() // 兜底空配置；nil 会让首个绑定调用 panic
	}
	// v1.0 bash 单元 → 引擎单元（用户级免授权迁移；系统级在下次保存任务时迁移）
	if n := deploy.MigrateUnits(a.paths, a.store); n > 0 {
		wruntime.LogInfo(a.ctx, fmt.Sprintf("已迁移 %d 个旧版任务单元到引擎模式", n))
	}
	go a.watchLoop()
}

func (a *App) shutdown(ctx context.Context) {}

// ---------- 绑定：设置 ----------

func (a *App) GetSettings() store.Settings { return a.store.Settings() }

func (a *App) SaveSettings(s store.Settings) error {
	s.TimerScope = strings.TrimSpace(s.TimerScope)
	if s.TimerScope != "user" && s.TimerScope != "system" {
		s.TimerScope = "user"
	}
	if err := a.store.SaveSettings(s); err != nil {
		return err
	}
	if s.DesktopEntry {
		if err := a.writeDesktopEntry(); err != nil {
			return fmt.Errorf("桌面快捷方式创建失败: %w", err)
		}
	} else {
		_ = os.Remove(desktopEntryPath())
	}
	return nil
}

func desktopEntryPath() string {
	d, _ := os.UserHomeDir()
	return filepath.Join(d, ".local", "share", "applications", "bdpan-manager.desktop")
}

func (a *App) writeDesktopEntry() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	icon := filepath.Join(a.paths.DataDir, "icons", "bdpan-manager.svg")
	_ = os.MkdirAll(filepath.Dir(icon), 0o755)
	_ = os.WriteFile(icon, []byte(appSVG), 0o644)
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Exec="%s"
Name=bdpan-sync 管理器
Comment=百度网盘分享同步管理
Icon=%s
Terminal=false
Categories=Network;Utility;
`, exe, icon)
	if err := os.MkdirAll(filepath.Dir(desktopEntryPath()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(desktopEntryPath(), []byte(entry), 0o644)
}

const appSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#7c5cff"/><stop offset="1" stop-color="#22d3ee"/></linearGradient></defs><rect x="4" y="4" width="56" height="56" rx="14" fill="#11151d"/><path d="M20 38a8 8 0 0 1 1.5-15.8A11 11 0 0 1 42 24a7 7 0 0 1 3 13.3" fill="none" stroke="url(#g)" stroke-width="4" stroke-linecap="round"/><path d="M32 46V30m0 0-6 6m6-6 6 6" fill="none" stroke="url(#g)" stroke-width="4" stroke-linecap="round" stroke-linejoin="round"/></svg>`

// ---------- 绑定：任务 ----------

type TaskView struct {
	store.Task
	Running      bool   `json:"running"`
	TimerEnabled string `json:"timer_enabled"`
	NextFire     string `json:"next_fire"`
	LastResult   string `json:"last_result"`
	LastExit     string `json:"last_exit"`
	LastExitTime string `json:"last_exit_time"`
	Phase        string `json:"phase"`
	PhaseTime    string `json:"phase_time"`
	PhaseMsg     string `json:"phase_msg"`
	Speed        string `json:"speed"`
	LogExists    bool   `json:"log_exists"`
	// 文件列表摘要（任务卡进度条）
	FilesTotal   int   `json:"files_total"`
	FilesDone    int   `json:"files_done"`
	FilesPending int   `json:"files_pending"`
	FilesActive  int   `json:"files_active"`
	FilesFailed  int   `json:"files_failed"`
	BytesTotal   int64 `json:"bytes_total"`
	BytesDone    int64 `json:"bytes_done"`
	HasQueue     bool  `json:"has_queue"`
}

// scopeFor 任务的部署层级：优先用任务上记录的 Scope（老任务/历史遗留为空时回退当前设置）
func (a *App) scopeFor(t store.Task) string {
	if t.Scope == deploy.ScopeUser || t.Scope == deploy.ScopeSystem {
		return t.Scope
	}
	if s := a.store.Settings(); s.TimerScope == deploy.ScopeSystem {
		return deploy.ScopeSystem
	}
	return deploy.ScopeUser
}

// Snapshot 一次任务视图聚合（前端快照驱动：watchLoop 变化时整包推送，
// 前端按任务 ID 增量渲染，不再轮询 listTasks + 整表重建）
type Snapshot struct {
	Gen   int64      `json:"gen"`
	Tasks []TaskView `json:"tasks"`
}

// collectSnapshot 聚合全部任务视图（systemctl 子进程 × 2/任务 + 状态/队列文件读取）
func (a *App) collectSnapshot() Snapshot {
	return Snapshot{Gen: time.Now().UnixMilli(), Tasks: a.listTaskViews()}
}

func (a *App) ListTasks() []TaskView {
	return a.listTaskViews()
}

func (a *App) listTaskViews() []TaskView {
	tasks := a.store.Tasks()
	views := make([]TaskView, 0, len(tasks))
	for _, t := range tasks {
		v := TaskView{Task: t}
		scope := a.scopeFor(t)
		svc := sysd.ShowUnit(scope, deploy.UnitName(t.ID)+".service")
		tmr := sysd.ShowUnit(scope, deploy.UnitName(t.ID)+".timer")
		v.Running = svc.Active == "active" || svc.Active == "activating"
		v.TimerEnabled = tmr.Enabled
		if t.Enabled && tmr.Enabled != "enabled" {
			v.TimerEnabled = "misconfigured"
		}
		v.NextFire = tmr.NextFire
		v.LastResult = svc.Result
		v.LastExit = svc.ExitStatus
		v.LastExitTime = svc.ExitTime
		if st := a.readState(t.ID); st != nil {
			v.Phase, v.PhaseTime, v.PhaseMsg = st.Phase, st.Time, st.Message
		}
		if _, err := os.Stat(t.LogFile); err == nil {
			v.LogExists = true
			if sp := lastSpeed(t.LogFile); sp != "" && v.Running {
				v.Speed = sp
			}
		}
		if st := a.queueStats(t.ID); st != nil {
			v.HasQueue = true
			v.FilesTotal, v.FilesDone, v.FilesPending = st.Total, st.Done, st.Pending
			v.FilesActive, v.FilesFailed = st.Active, st.Failed
			v.BytesTotal, v.BytesDone = st.BytesTotal, st.BytesDone
		}
		views = append(views, v)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].CreatedAt.Before(views[j].CreatedAt) })
	return views
}

// queueStats 带缓存的队列摘要（下载中队列每 ~2s 变一次，卡片轮询不必反复解析大 JSON）
func (a *App) queueStats(id string) *engine.Stats {
	p := engine.QueuePath(a.paths.StateDir, id)
	fi, err := os.Stat(p)
	if err != nil {
		return nil
	}
	a.mu.Lock()
	if c, ok := a.queueCache[id]; ok && c.mod.Equal(fi.ModTime()) && c.size == fi.Size() {
		a.mu.Unlock()
		return &c.stats
	}
	a.mu.Unlock()
	q, err := engine.LoadQueue(a.paths.StateDir, id)
	if err != nil {
		return nil
	}
	t, ok := a.store.Task(id)
	if !ok {
		return nil
	}
	st := q.Stats2(deploy.PrefsFromTask(t))
	a.mu.Lock()
	a.queueCache[id] = queueCacheEnt{mod: fi.ModTime(), size: fi.Size(), stats: st}
	a.mu.Unlock()
	return &st
}

func (a *App) readState(id string) *store.TaskState {
	b, err := os.ReadFile(filepath.Join(a.paths.StateDir, "task-"+id+".json"))
	if err != nil {
		return nil
	}
	var ts store.TaskState
	if json.Unmarshal(b, &ts) == nil {
		return &ts
	}
	return nil
}

var speedRe = regexp.MustCompile(`\d+(?:\.\d+)?\s*[KMGT]?B/s`)

func lastSpeed(logFile string) string {
	b, err := os.ReadFile(logFile)
	if err != nil {
		return ""
	}
	if len(b) > 8192 {
		b = b[len(b)-8192:]
	}
	ms := speedRe.FindAllString(string(b), -1)
	if len(ms) == 0 {
		return ""
	}
	return ms[len(ms)-1]
}

// ValidateCalendarBridge 前端校验 OnCalendar
func (a *App) ValidateCalendarBridge(expr string) error { return sysd.ValidateCalendar(expr) }

// SaveTask 创建/更新任务并部署（脚本 + systemd 单元）
func (a *App) SaveTask(t store.Task) (store.Task, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.store.Settings()

	t.Name = strings.TrimSpace(t.Name)
	t.ShareURL = strings.TrimSpace(t.ShareURL)
	t.LocalDir = strings.TrimSpace(t.LocalDir)
	t.StagingRoot = strings.TrimSpace(t.StagingRoot)
	t.Schedule = strings.TrimSpace(t.Schedule)
	if t.Name == "" || t.ShareURL == "" || t.LocalDir == "" {
		return t, fmt.Errorf("任务名、分享链接、保存目录均为必填")
	}
	// 任务名会进 systemd 单元 Description 与日志行：换行会注入新段
	if strings.ContainsAny(t.Name, "\r\n") {
		return t, fmt.Errorf("任务名不能包含换行")
	}
	if t.ID != "" && !deploy.ValidID(t.ID) {
		return t, fmt.Errorf("任务 ID 非法（须为 8 位十六进制）")
	}
	if !strings.Contains(t.ShareURL, "pan.baidu.com") && !strings.Contains(t.ShareURL, "bdlink=") {
		return t, fmt.Errorf("分享链接不像百度网盘链接（需包含 pan.baidu.com）")
	}
	if err := sysd.ValidateCalendar(t.Schedule); err != nil {
		return t, err
	}
	switch t.OverwriteMode {
	case "skip", "md5", "size", "mtime", "overwrite":
	default:
		t.OverwriteMode = s.DefaultOverwrite
	}
	if t.StagingRoot == "" {
		t.StagingRoot = "/apps/bdpan-sync"
	}
	if t.ID == "" {
		t.ID = deploy.RandID()
		t.CreatedAt = time.Now()
	} else if old, ok := a.store.Task(t.ID); ok {
		// 编辑表单不回传这些字段：创建时间与文件管理偏好（勾选/类型筛选）只能由
		// UpdateTaskPrefs（文件抽屉）改，这里保留原值，否则一次"保存"会把 v1.1
		// 的勾选与筛选全部清空
		t.CreatedAt = old.CreatedAt
		t.IncludeExt, t.ExcludeExt = old.IncludeExt, old.ExcludeExt
		t.Deselected, t.Reselected = old.Deselected, old.Reselected
	} else if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now()
	}
	if t.LogFile == "" {
		t.LogFile = filepath.Join(s.LogDir, "task-"+t.ID+".log")
	}
	if err := os.MkdirAll(t.LocalDir, 0o755); err != nil {
		return t, fmt.Errorf("保存目录不可创建/不可写: %w", err)
	}

	// 部署层级变化时先清旧层级的单元，否则两边同时 enable（双触发），
	// 删除时还会留孤儿定时器继续触发
	t.Scope = s.TimerScope
	if runtime.GOOS != "windows" {
		if old, ok := a.store.Task(t.ID); ok && old.Scope != t.Scope {
			deploy.Remove(a.paths, old)
		}
	}

	if err := deploy.Deploy(a.paths, t, s); err != nil {
		return t, err
	}
	if err := a.store.UpsertTask(t); err != nil {
		return t, err
	}
	a.pushSnapshot()
	return t, nil
}

func (a *App) DeleteTask(id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, err := a.store.DeleteTask(id)
	if err != nil {
		return err
	}
	deploy.Remove(a.paths, t) // 按任务记录的层级清单元，另一层级尽力清（历史孤儿）
	_ = t                     // 日志文件与 LOCAL_DIR 数据保留
	a.pushSnapshot()
	return nil
}

func (a *App) RunTaskNow(id string) error {
	t, ok := a.store.Task(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	if err := sysd.Start(a.scopeFor(t), deploy.UnitName(id)+".service"); err != nil {
		return err
	}
	a.pushSnapshot()
	return nil
}

func (a *App) StopTask(id string) error {
	t, ok := a.store.Task(id)
	if !ok {
		return fmt.Errorf("任务不存在")
	}
	if err := sysd.Stop(a.scopeFor(t), deploy.UnitName(id)+".service"); err != nil {
		return err
	}
	a.pushSnapshot()
	return nil
}

func (a *App) GetTaskLog(id string, maxLines int) []string {
	t, ok := a.store.Task(id)
	if !ok {
		return []string{"任务不存在"}
	}
	if maxLines <= 0 {
		maxLines = 400
	}
	f, err := os.Open(t.LogFile)
	if err != nil {
		return []string{"(暂无日志: " + t.LogFile + ")"}
	}
	defer f.Close()
	// 只读尾部 512KB：进度行再多也不会拖垮渲染
	const tail = 512 * 1024
	st, err := f.Stat()
	if err != nil {
		return []string{"(日志不可读)"}
	}
	off := int64(0)
	if st.Size() > tail {
		off = st.Size() - tail
	}
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return []string{"(日志不可读: " + err.Error() + ")"}
	}
	// 对齐到行边界，避免半行/半个 UTF-8 字符
	if off > 0 {
		if i := bytes.IndexAny(buf, "\r\n"); i > 0 {
			buf = buf[i:]
		}
	}
	lines := terminalize(string(buf), 600)
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}

// terminalize 模拟终端对 \r 的覆盖语义：BaiduPCS-Go 的进度条用 \r 刷新同一行，
// 原样渲染会变成巨型糊行；这里让后续片段覆盖前面的，只留每个 \r 段的最终状态。
// maxLine 限制单行最大字节，防止病态超长行。
func terminalize(s string, maxLine int) []string {
	var out []string
	cur := make([]byte, 0, 256)
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.ToValidUTF8(string(cur), ""))
		} else {
			out = append(out, "")
		}
		cur = cur[:0]
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\r':
			cur = cur[:0]
		case '\n':
			flush()
		default:
			if len(cur) < maxLine {
				cur = append(cur, s[i])
			}
		}
	}
	if len(cur) > 0 {
		out = append(out, strings.ToValidUTF8(string(cur), ""))
	}
	return out
}

func (a *App) GetJournal(lines int) []string {
	if lines <= 0 {
		lines = 300
	}
	if runtime.GOOS == "windows" {
		// Windows 无 journald：读各任务日志尾部拼接
		var out []string
		for _, t := range a.store.Tasks() {
			if ls := sysd.Journal(deploy.ScopeUser, deploy.UnitName(t.ID)+".service", lines/4+10); len(ls) > 0 {
				out = append(out, "── "+t.Name+" ──")
				out = append(out, ls...)
			}
		}
		if len(out) == 0 {
			return []string{"(尚无任务日志)"}
		}
		return terminalize(strings.Join(out, "\n"), 600)[len(out)-min(lines, len(out)):]
	}
	scope := deploy.ScopeUser
	if a.store.Settings().TimerScope == deploy.ScopeSystem {
		scope = deploy.ScopeSystem
	}
	prefix := "--user"
	if scope == deploy.ScopeSystem {
		prefix = "--system"
	}
	args := []string{prefix, "-n", fmt.Sprint(lines), "--no-pager", "-o", "short-precise"}
	for _, u := range []string{"bdpan-sync-*"} {
		args = append(args, "-u", u)
	}
	out, err := exec.Command("journalctl", args...).CombinedOutput()
	if err != nil {
		// journalctl 出错时 stderr 会混入 CombinedOutput（如尚无 bdpan-sync-* 日志时的
		// "Failed to add filter for units: No data available"），原样展示反而误导
		return []string{"(无日志: 尚无 bdpan-sync 任务在 journal 中产生记录)"}
	}
	// journal 条目同样可能内嵌 \r 进度，统一按终端语义折叠
	folded := terminalize(strings.TrimRight(string(out), "\n"), 600)
	if len(folded) > lines {
		folded = folded[len(folded)-lines:]
	}
	return folded
}

// ---------- 绑定：BaiduPCS-Go ----------

type ToolInfo struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	Latest  string `json:"latest"`
	OK      bool   `json:"ok"`
}

func (a *App) GetToolInfo() ToolInfo {
	s := a.store.Settings()
	path, ver := bpcs.Locate(s.BPCSPath)
	info := ToolInfo{Path: path, Version: ver}
	if ver != "" {
		s.BPCSPath = path
		_ = a.store.SaveSettings(s)
		info.OK = true
	}
	if tag, err := bpcs.LatestVersion(); err == nil {
		info.Latest = tag
	}
	return info
}

func (a *App) LocateBPCS() ToolInfo {
	s := a.store.Settings()
	path, ver := bpcs.Locate(s.BPCSPath)
	if ver != "" {
		s.BPCSPath = path
		_ = a.store.SaveSettings(s)
	}
	return ToolInfo{Path: path, Version: ver, OK: ver != ""}
}

func (a *App) InstallBPCS() ToolInfo {
	s := a.store.Settings()
	home, _ := os.UserHomeDir()
	dest, err := bpcs.Install(filepath.Join(home, ".local", "bin"), func(pct int, msg string) {
		wruntime.EventsEmit(a.ctx, "install-progress", map[string]interface{}{"pct": pct, "msg": msg})
	})
	if err != nil {
		wruntime.EventsEmit(a.ctx, "install-progress", map[string]interface{}{"pct": -1, "msg": err.Error()})
		return ToolInfo{Path: s.BPCSPath}
	}
	s.BPCSPath = dest
	_ = a.store.SaveSettings(s)
	return ToolInfo{Path: dest, Version: bpcs.Version(dest), OK: true}
}

func (a *App) LoginStatus() map[string]interface{} {
	s := a.store.Settings()
	ok, info := bpcs.QuotaOK(s.BPCSPath)
	return map[string]interface{}{"ok": ok, "info": info, "path": s.BPCSPath}
}

func (a *App) LoginWithCookies(cookies string) (bool, string) {
	cookies = strings.TrimSpace(cookies)
	if cookies == "" {
		return false, "cookie 不能为空"
	}
	if !strings.Contains(cookies, "BDUSS") {
		return false, "cookie 中缺少 BDUSS"
	}
	s := a.store.Settings()
	ok, msg, err := bpcs.LoginWithCookies(s.BPCSPath, cookies)
	if err != nil {
		return ok, msg + " | " + err.Error()
	}
	return ok, msg
}

// ---------- 绑定：系统状态 ----------

func (a *App) ToggleLinger(on bool) (bool, error) {
	if err := sysd.SetLinger(on); err != nil {
		cur, _ := sysd.LingerState()
		return cur, err
	}
	cur, _ := sysd.LingerState()
	return cur, nil
}

type SysStatus struct {
	Version        string `json:"version"`
	Platform       string `json:"platform"`
	BPCSPath       string `json:"bpcs_path"`
	BPCSVersion    string `json:"bpcs_version"`
	BPCSLatest     string `json:"bpcs_latest"`
	BPCSUpToDate   bool   `json:"bpcs_up_to_date"`
	LoggedIn       bool   `json:"logged_in"`
	LoginInfo      string `json:"login_info"`
	Linger         bool   `json:"linger"`
	TimerScope     string `json:"timer_scope"`
	TasksTotal     int    `json:"tasks_total"`
	TasksEnabled   int    `json:"tasks_enabled"`
	TasksRunning   int    `json:"tasks_running"`
	LegacyDetected bool   `json:"legacy_detected"`
	Notify         bool   `json:"notify"`
}

func (a *App) LegacyDetected() bool { return deploy.LegacyDetected() }

func (a *App) GetStatus() SysStatus {
	s := a.store.Settings()
	st := SysStatus{
		Version: a.ver, TimerScope: s.TimerScope, Notify: s.Notify,
		Platform: runtime.GOOS, LegacyDetected: deploy.LegacyDetected(),
	}
	if path, ver := bpcs.Locate(s.BPCSPath); ver != "" {
		st.BPCSPath, st.BPCSVersion, st.BPCSUpToDate = path, ver, true
		if tag, err := bpcs.LatestVersion(); err == nil {
			st.BPCSLatest = tag
			st.BPCSUpToDate = tag == ver
		}
	} else {
		st.BPCSPath = s.BPCSPath
	}
	if ok, info := bpcs.QuotaOK(s.BPCSPath); ok {
		st.LoggedIn, st.LoginInfo = true, info
	}
	st.Linger, _ = sysd.LingerState()
	for _, v := range a.ListTasks() {
		st.TasksTotal++
		if v.Enabled {
			st.TasksEnabled++
		}
		if v.Running {
			st.TasksRunning++
		}
	}
	return st
}

// ---------- 绑定：旧部署迁移 ----------

func (a *App) ImportLegacy() (store.Task, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	kv, err := deploy.ParseLegacyConf()
	if err != nil {
		return store.Task{}, "", err
	}
	s := a.store.Settings()
	t := store.Task{
		ID: deploy.RandID(), Name: "旧版导入任务", ShareURL: kv["SHARE_URL"],
		LocalDir: kv["LOCAL_DIR"], StagingRoot: kv["STAGING_ROOT"],
		Schedule: s.DefaultSchedule, OverwriteMode: "skip", DeleteLocal: false,
		LogFile: kv["LOG_FILE"], Enabled: false, CreatedAt: time.Now(),
	}
	if t.LocalDir == "" || t.ShareURL == "" {
		return t, "", fmt.Errorf("旧配置缺少 SHARE_URL/LOCAL_DIR")
	}
	if t.LogFile == "" {
		t.LogFile = filepath.Join(s.LogDir, "task-"+t.ID+".log")
	}
	if t.StagingRoot == "" {
		t.StagingRoot = "/apps/share-sync"
	}
	if err := os.MkdirAll(t.LocalDir, 0o755); err != nil {
		return t, "", err
	}
	if s.TimerScope == "system" {
		err = deploy.DeploySystem(a.paths, t, s)
	} else {
		err = deploy.DeployUser(a.paths, t, s)
	}
	if err != nil {
		return t, "", err
	}
	if err := a.store.UpsertTask(t); err != nil {
		return t, "", err
	}
	deploy.StopLegacy() // 停用旧 timer，避免与导入任务重复拉取
	msg := "已导入并停用旧 timer（旧脚本/单元保留，可在“卸载”里彻底清理）"
	return t, msg, nil
}

// ---------- 绑定：卸载 ----------

type UninstallOptions struct {
	RemoveBPCS   bool `json:"remove_bpcs"`
	RemoveLogs   bool `json:"remove_logs"`
	RemoveConfig bool `json:"remove_config"`
	CleanLegacy  bool `json:"clean_legacy"`
}

func (a *App) Uninstall(opts UninstallOptions) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var report []string
	s := a.store.Settings()

	for _, t := range a.store.Tasks() {
		deploy.Remove(a.paths, t) // 两层级都清，不留孤儿定时器
		report = append(report, "已移除任务 "+t.Name+" 的服务与脚本（数据保留: "+t.LocalDir+"）")
	}

	if opts.CleanLegacy {
		deploy.RemoveLegacy()
		report = append(report, "已清理旧版 bdpan-share-sync 单元/脚本/配置")
	}
	if opts.RemoveBPCS && s.BPCSPath != "" {
		if safeDeletePath(s.BPCSPath) {
			_ = os.Remove(s.BPCSPath)
			_ = os.Remove(s.BPCSPath + ".bak")
			report = append(report, "已删除 BaiduPCS-Go: "+s.BPCSPath)
		} else {
			report = append(report, "跳过删除 BaiduPCS-Go：路径不像程序文件（"+s.BPCSPath+"）")
		}
	}
	if opts.RemoveLogs {
		if safeDeletePath(s.LogDir) {
			_ = os.RemoveAll(s.LogDir)
			report = append(report, "已删除日志目录: "+s.LogDir)
		} else {
			report = append(report, "跳过删除日志目录：路径不安全（"+s.LogDir+"）")
		}
	}
	if opts.RemoveConfig {
		_ = os.Remove(a.store.Path())
		report = append(report, "已删除本程序配置")
	}
	_ = os.Remove(desktopEntryPath())
	report = append(report, "本地归档数据一律未动。")
	return strings.Join(report, "\n"), nil
}

// safeDeletePath 卸载时删除用户可配置路径的最小防线：必须是绝对路径且至少三层
// （配置被误填成 "/" 或 "/usr" 时不至于删掉系统目录）。
func safeDeletePath(p string) bool {
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	clean := filepath.Clean(p)
	return clean != "/" && strings.Count(strings.Trim(clean, "/"), "/") >= 2
}

func (a *App) OpenPath(p string) error {
	return exec.Command("xdg-open", p).Start()
}

// ---------- 事件监听循环 ----------

func (a *App) watchLoop() {
	var last []byte
	lastPhases := map[string]string{}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-tick.C:
			snap := a.collectSnapshot()
			// 阶段变化 → toast 事件（完成/失败/跳过）
			phases := map[string]string{}
			for _, t := range snap.Tasks {
				phases[t.ID] = t.Phase
				if prev, ok := lastPhases[t.ID]; ok && prev != t.Phase {
					wruntime.EventsEmit(a.ctx, "task-event", map[string]string{
						"task_id": t.ID, "task_name": t.Name, "phase": t.Phase,
						"message": t.PhaseMsg, "time": t.PhaseTime,
					})
				}
			}
			lastPhases = phases
			// 任务内容有变化才推送（比较 Tasks，不含 Gen 时间戳——否则每 2s 必发）
			if b, err := json.Marshal(snap.Tasks); err == nil && !bytes.Equal(b, last) {
				last = b
				wruntime.EventsEmit(a.ctx, "snapshot", snap)
			}
		}
	}
}

// pushSnapshot 立即采集并推送一次快照（用户操作后调用，消除等待 2s tick 的迟钝）
func (a *App) pushSnapshot() {
	if a.ctx == nil {
		return
	}
	wruntime.EventsEmit(a.ctx, "snapshot", a.collectSnapshot())
}

// ---------- 自检 ----------

func (a *App) CheckSelf() []string {
	var out []string
	pass := func(ok bool, name, detail string) {
		mark := "PASS"
		if !ok {
			mark = "FAIL"
		}
		out = append(out, fmt.Sprintf("[%s] %s: %s", mark, name, detail))
	}
	st := a.store.Settings()
	_, err := store.Open()
	pass(err == nil, "配置存储", a.store.Path())
	// 引擎进度解析器自检
	if dl, total, _, ok := engine.ParseProgress("↓ 100.00MB/1.20GB 2.50MB/s"); ok && total > dl && dl == 104857600 {
		pass(true, "引擎进度解析器", "100.00MB/1.20GB")
	} else {
		pass(false, "引擎进度解析器", "解析失败")
	}
	// 单元渲染 + systemd-analyze verify
	svcText, _ := deploy.UnitTexts(store.Task{ID: "test0001", Name: "自检", Schedule: "*:0/30"}, deploy.EngineBin())
	tmp, _ := os.MkdirTemp("", "bdpan-check-*")
	defer os.RemoveAll(tmp)
	up := filepath.Join(tmp, "t.service")
	_ = os.WriteFile(up, []byte(svcText), 0o644)
	o, e := exec.Command("systemd-analyze", "verify", up).CombinedOutput()
	pass(e == nil, "单元校验 systemd-analyze verify", strings.TrimSpace(string(o)))
	// systemctl 可用
	e = sysd.DaemonReload()
	pass(e == nil, "systemctl --user daemon-reload", "")
	// BaiduPCS-Go
	path, ver := bpcs.Locate(st.BPCSPath)
	pass(ver != "", "BaiduPCS-Go 定位", path+" "+ver)
	if ver != "" {
		ok, info := bpcs.QuotaOK(path)
		pass(ok, "百度账号登录", info)
		if ok {
			// 引擎清单解析器：解析真实二进制的实时输出
			c := exec.Command(path, "ls", "-l", "/")
			c.Env = append(os.Environ(), "LC_ALL=C")
			if out2, err := c.CombinedOutput(); err == nil {
				n := len(engine.ParseLSL(string(out2)))
				pass(n > 0, "引擎清单解析器（真实输出）", fmt.Sprintf("解析 / 得到 %d 项", n))
			} else {
				pass(false, "引擎清单解析器（真实输出）", err.Error())
			}
		}
	}
	// 日历
	e = sysd.ValidateCalendar(st.DefaultSchedule)
	pass(e == nil, "默认 OnCalendar", st.DefaultSchedule)
	return out
}

func runSelfCheck() int {
	app := NewApp("dev")
	st, err := store.Open()
	if err != nil {
		fmt.Println("[FAIL] 配置存储:", err)
		return 1
	}
	app.store = st
	lines := app.CheckSelf()
	for _, l := range lines {
		fmt.Println(l)
	}
	for _, l := range lines {
		if strings.HasPrefix(l, "[FAIL]") {
			return 1
		}
	}
	return 0
}
