// Package headless 无 GUI 的同步引擎 CLI：与 GUI 共用 store/deploy/script，
// 可部署在无桌面环境的服务器（配合 cron/systemd timer）或 Docker（内置 daemon）。
package headless

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"bdpanmanager/internal/bpcs"
	"bdpanmanager/internal/deploy"
	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/sched"
	"bdpanmanager/internal/store"
	"bdpanmanager/internal/taskctl"
)

var (
	headlessVersion = "1.1.0"
	headlessCommit  = "unknown"
	headlessDate    = "unknown"
)

func headlessFullVersion() string {
	return fmt.Sprintf("%s (%s, built %s)", headlessVersion, headlessCommit, headlessDate)
}

type App struct {
	paths deploy.Paths
	store *store.Store
}

func New() (*App, error) {
	st, err := store.Open()
	if err != nil {
		return nil, err
	}
	return &App{paths: deploy.NewPaths(), store: st}, nil
}

// Main headless 子命令入口，返回退出码
func Main(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	if args[0] == "--version" || args[0] == "-v" {
		fmt.Println("bdpan-headless", headlessFullVersion())
		return 0
	}
	app, err := New()
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置打开失败:", err)
		return 1
	}
	switch args[0] {
	case "sync":
		return cmdSync(app, args[1:])
	case "tasks":
		return cmdTasks(app)
	case "status":
		return cmdStatus(app)
	case "files":
		return cmdFiles(app, args[1:])
	case "refresh":
		return cmdRefresh(app, args[1:])
	case "prio":
		return cmdPrio(app, args[1:])
	case "select":
		return cmdSelect(app, args[1:])
	case "filter":
		return cmdFilter(app, args[1:])
	case "pause":
		return cmdPauseResume(app, args[1:], "pause")
	case "resume":
		return cmdPauseResume(app, args[1:], "resume")
	case "tui":
		return cmdTUI(app, args[1:])
	case "login":
		return cmdLogin(app, args[1:])
	case "import-legacy":
		return cmdImportLegacy(app, args[1:])
	case "daemon":
		return cmdDaemon(app, args[1:])
	case "help", "-h", "--help":
		usage()
		return 0
	default:
		fmt.Fprintln(os.Stderr, "未知子命令:", args[0])
		usage()
		return 2
	}
}

func usage() {
	fmt.Print(`bdpan-headless —— 百度网盘分享同步（无 GUI 引擎，与 bdpan-manager GUI 同配置同引擎）

用法:
  bdpan-headless sync [--task <id|名称>] [--all]      手动跑一轮（cron/systemd timer 用这个）
  bdpan-headless daemon [--interval 30s]              内置调度器（Docker 用）
  bdpan-headless tasks                                列出任务
  bdpan-headless status                               总览（登录/工具/任务/下次触发）

文件列表管理（下载软件式队列）:
  bdpan-headless files --task X [--flat] [--status S] 文件树/清单：每文件进度与状态
  bdpan-headless refresh --task X                     刷新同步源：新文件入队（不重启任务）
  bdpan-headless prio --task X --paths a,b [--preempt]|--clear   优先/插队
  bdpan-headless select --task X --paths a [--on]     勾选/取消勾选（目录作用于子树）
  bdpan-headless filter --task X [--include e1,e2] [--exclude e3] [--clear]  类型筛选
  bdpan-headless pause --task X / resume --task X     暂停/恢复运行中的同步
  bdpan-headless tui                                  全屏终端管理界面

账号与迁移:
  bdpan-headless login -cookies "BDUSS=…; STOKEN=…"   登录百度账号（headless 环境用它）
  bdpan-headless import-legacy [--enable] [--clean]   迁移旧版 bdpan-share-sync 部署
  bdpan-headless help

配置: $XDG_CONFIG_HOME/bdpan-manager/config.json（与 GUI 完全同一路径与字段）
队列: XDG_STATE_HOME/bdpan-manager/task-<id>.queue.json（每文件状态/进度/优先级）
日志: 每任务一个文件（设置里的 log_dir）；引擎带每任务 flock + 全局串行锁，
      上一轮没跑完时后续触发直接跳过。
`)
}

// ---------- sync ----------

func cmdSync(app *App, args []string) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	taskSel := fs.String("task", "", "任务 id 或名称（模糊匹配）")
	all := fs.Bool("all", false, "运行全部已启用任务")
	force := fs.Bool("force", false, "连已停用的任务也运行（显式指定 --task 时）")
	_ = fs.Parse(args)

	tasks := app.store.Tasks()
	var picked []store.Task
	switch {
	case *taskSel != "":
		for _, t := range tasks {
			if t.ID == *taskSel || strings.Contains(t.Name, *taskSel) ||
				strings.EqualFold(t.Name, *taskSel) {
				picked = append(picked, t)
			}
		}
		if len(picked) == 0 {
			fmt.Fprintln(os.Stderr, "未找到任务:", *taskSel)
			return 1
		}
	case *all:
		for _, t := range tasks {
			if t.Enabled {
				picked = append(picked, t)
			}
		}
	default:
		fmt.Fprintln(os.Stderr, "需要 --task <id|名称> 或 --all")
		return 2
	}

	s := app.store.Settings()
	// v1.0 bash 单元自动迁移到引擎模式（用户级；系统级在 GUI 保存任务时迁移）
	if n := deploy.MigrateUnits(app.paths, app.store); n > 0 {
		fmt.Printf("已迁移 %d 个旧版任务单元到引擎模式\n", n)
	}
	rc := 0
	for _, t := range picked {
		// 帮助文本语义：--all 只跑已启用任务；--task 显式指定时停用任务也要
		// --force 才运行（原条件里的 *all 使 --force 形同虚设）
		if !t.Enabled && !*force && *all {
			continue
		}
		if !t.Enabled && !*force && !*all {
			fmt.Printf("==== 跳过已停用任务 %s (%s)（--force 可强制运行）====\n", t.Name, t.ID)
			continue
		}
		fmt.Printf("==== 运行任务 %s (%s) ====\n", t.Name, t.ID)
		code := app.runTask(t, s)
		fmt.Printf("==== 任务 %s 退出码 %d ====\n", t.Name, code)
		if code != 0 {
			rc = code
		}
	}
	return rc
}

// runTask 进程内跑引擎（锁/守卫/队列全在引擎里）；ctx 取消 = SIGTERM 优雅续传
func (a *App) runTaskCtx(ctx context.Context, t store.Task, s store.Settings) int {
	cfg := deploy.EngineConfig(a.paths, a.store, t, s)
	return engine.Run(ctx, cfg)
}

func (a *App) runTask(t store.Task, s store.Settings) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	go func() {
		<-sig
		cancel()
	}()
	return a.runTaskCtx(ctx, t, s)
}

// ---------- tasks / status ----------

func cmdTasks(app *App) int {
	tasks := app.store.Tasks()
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].CreatedAt.Before(tasks[j].CreatedAt) })
	if len(tasks) == 0 {
		fmt.Println("(无任务；用 GUI 添加，或 import-legacy 迁移旧部署)")
		return 0
	}
	fmt.Printf("%-10s %-4s %-22s %-10s %-8s %s\n", "ID", "启用", "频次", "策略", "状态", "名称/本地目录")
	for _, t := range tasks {
		st := "停用"
		if t.Enabled {
			st = "启用"
		}
		active := ""
		if taskctl.Running(t.ID) { // 与 pause/prio 同一判据，Docker 下也准
			active = "运行中"
		}
		fmt.Printf("%-10s %-4v %-22s %-10s %-8s %s\n  → %s\n",
			t.ID, t.Enabled, t.Schedule, t.OverwriteMode, st+active, t.Name, t.LocalDir)
	}
	return 0
}

func cmdStatus(app *App) int {
	s := app.store.Settings()
	path, ver := bpcs.Locate(s.BPCSPath)
	fmt.Printf("BaiduPCS-Go : %s %s\n", path, ver)
	if ver == "" {
		fmt.Println("  ⚠ 未找到，先安装或修正设置里的 bpcs_path")
	} else if ok, info := bpcs.QuotaOK(path); ok {
		fmt.Println("  登录       : ✓ " + info)
	} else {
		fmt.Println("  登录       : ✗ 未登录（用 `login` 子命令）")
	}
	tasks := app.store.Tasks()
	fmt.Printf("任务        : %d 个（启用 %d）\n", len(tasks), countEnabled(tasks))
	for _, t := range tasks {
		tmr := "停用"
		if t.Enabled {
			tmr = "启用"
		}
		next := "-"
		if sched.Supported(t.Schedule) {
			if n, err := sched.Next(t.Schedule, time.Now()); err == nil {
				next = n.Format("2006-01-02 15:04:05")
			}
		}
		fmt.Printf("  [%s] %-20s %-24s 下次(headless): %s\n", tmr, t.Name, t.Schedule, next)
	}
	return 0
}

func countEnabled(ts []store.Task) int {
	n := 0
	for _, t := range ts {
		if t.Enabled {
			n++
		}
	}
	return n
}

// ---------- login ----------

func cmdLogin(app *App, args []string) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	cookies := fs.String("cookies", "", "完整 cookie 串，如 \"BDUSS=xxx; STOKEN=yyy\"")
	bduss := fs.String("bduss", "", "BDUSS 值")
	stoken := fs.String("stoken", "", "STOKEN 值（转存必需）")
	_ = fs.Parse(args)

	c := strings.TrimSpace(*cookies)
	if c == "" && *bduss != "" {
		c = "BDUSS=" + *bduss
		if *stoken != "" {
			c += "; STOKEN=" + *stoken
		}
	}
	if c == "" {
		fmt.Fprintln(os.Stderr, "需要 -cookies 或 -bduss/-stoken（浏览器 F12 → Application → Cookies → pan.baidu.com）")
		return 2
	}
	s := app.store.Settings()
	if path, ver := bpcs.Locate(s.BPCSPath); ver != "" {
		s.BPCSPath = path
		_ = app.store.SaveSettings(s)
	}
	ok, msg, err := bpcs.LoginWithCookies(s.BPCSPath, c)
	fmt.Println(strings.TrimSpace(msg))
	if err != nil {
		fmt.Println("校验:", err)
	}
	if ok {
		fmt.Println("✓ 登录成功")
		return 0
	}
	fmt.Println("✗ 登录失败")
	return 1
}

// ---------- import-legacy ----------

func cmdImportLegacy(app *App, args []string) int {
	fs := flag.NewFlagSet("import-legacy", flag.ContinueOnError)
	enable := fs.Bool("enable", false, "导入后立即启用定时")
	clean := fs.Bool("clean", false, "导入后清理旧版单元/脚本/配置（数据不动）")
	_ = fs.Parse(args)

	kv, err := deploy.ParseLegacyConf()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	s := app.store.Settings()
	t := store.Task{
		ID: deploy.RandID(), Name: "旧版导入任务",
		ShareURL: kv["SHARE_URL"], LocalDir: kv["LOCAL_DIR"],
		StagingRoot: kv["STAGING_ROOT"], Schedule: s.DefaultSchedule,
		OverwriteMode: "skip", DeleteLocal: false,
		LogFile: kv["LOG_FILE"], Enabled: *enable, CreatedAt: time.Now(),
	}
	if t.LocalDir == "" || t.ShareURL == "" {
		fmt.Fprintln(os.Stderr, "旧配置缺少 SHARE_URL/LOCAL_DIR")
		return 1
	}
	if t.LogFile == "" {
		t.LogFile = filepath.Join(s.LogDir, "task-"+t.ID+".log")
	}
	if t.StagingRoot == "" {
		t.StagingRoot = "/apps/share-sync"
	}
	if err := os.MkdirAll(t.LocalDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "本地目录不可写:", err)
		return 1
	}

	var deployErr error
	if s.TimerScope == "system" {
		deployErr = deploy.DeploySystem(app.paths, t, s)
	} else {
		deployErr = deploy.DeployUser(app.paths, t, s)
	}
	if deployErr != nil {
		fmt.Fprintln(os.Stderr, "部署失败:", deployErr)
		return 1
	}
	if err := app.store.UpsertTask(t); err != nil {
		fmt.Fprintln(os.Stderr, "保存失败:", err)
		return 1
	}
	deploy.StopLegacy()
	fmt.Printf("✓ 已导入任务 %s (id=%s)，旧 timer 已停用\n", t.Name, t.ID)
	if *clean {
		deploy.RemoveLegacy()
		fmt.Println("✓ 旧版单元/脚本/配置已清理（数据未动）")
	}
	return 0
}

// ---------- daemon（内置调度器，Docker 场景） ----------

func cmdDaemon(app *App, args []string) int {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	interval := fs.Duration("interval", 30*time.Second, "检查周期")
	_ = fs.Parse(args)

	if n := deploy.MigrateUnits(app.paths, app.store); n > 0 {
		fmt.Printf("[daemon] 已迁移 %d 个旧版任务单元到引擎模式\n", n)
	}
	fmt.Printf("daemon 启动：每 %s 检查一次到期任务（Ctrl-C 退出）\n", interval)
	ctx, cancel := context.WithCancel(context.Background())
	go onSignal(cancel)

	// 每任务的上次运行时间（内存 + 落盘，重启不重置）
	lastRun := map[string]time.Time{}
	loadLastRun := func(id string) time.Time {
		if t, ok := lastRun[id]; ok {
			return t
		}
		if b, err := os.ReadFile(filepath.Join(app.paths.StateDir, "task-"+id+".lastrun")); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
				t := time.Unix(v, 0)
				lastRun[id] = t
				return t
			}
		}
		return time.Time{}
	}
	saveLastRun := func(id string, ts time.Time) {
		lastRun[id] = ts
		_ = os.MkdirAll(app.paths.StateDir, 0o755)
		_ = os.WriteFile(filepath.Join(app.paths.StateDir, "task-"+id+".lastrun"),
			[]byte(strconv.FormatInt(ts.Unix(), 10)), 0o644)
	}

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	// 启动即先跑一轮检查
	check := func() {
		// 每周期重读配置：GUI 是独立进程，新建/停用/改频次只会写 config.json，
		// 用启动时的内存快照会让 daemon 永远看不到变更
		st, err := store.Open()
		if err != nil {
			fmt.Printf("[daemon] 配置读取失败，本轮跳过: %v\n", err)
			return
		}
		app.store = st
		s := app.store.Settings()
		for _, t := range app.store.Tasks() {
			if !t.Enabled {
				continue
			}
			last := loadLastRun(t.ID)
			next, err := sched.Next(t.Schedule, last)
			if err != nil {
				warnOnce(t.ID, "跳过（headless 调度不支持该 OnCalendar，建议外部 cron + `sync --task %s`）: %v", t.ID, err)
				continue
			}
			if next.After(time.Now()) {
				continue
			}
			fmt.Printf("[daemon] %s 到期（槽位 %s），开始同步\n", t.Name, next.Format("01-02 15:04"))
			saveLastRun(t.ID, time.Now()) // 先记，防止超长运行期间反复到期
			if code := app.runTaskCtx(ctx, t, s); code != 0 {
				fmt.Printf("[daemon] 任务 %s 退出码 %d\n", t.Name, code)
			}
		}
	}
	check()
	for {
		select {
		case <-ctx.Done():
			fmt.Println("daemon 退出")
			return 0
		case <-ticker.C:
			check()
		}
	}
}

var warned = map[string]bool{}

func warnOnce(key, format string, v ...interface{}) {
	if warned[key] {
		return
	}
	warned[key] = true
	fmt.Printf("[daemon][警告] "+format+"\n", v...)
}

func onSignal(cancel context.CancelFunc) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	cancel()
}
