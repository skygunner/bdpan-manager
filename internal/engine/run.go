// run.go —— 引擎主循环：锁 → 预检 → 清单刷新/恢复 → 逐文件下载（优先级/勾选/
// 筛选）→ 镜像清理 → staging 清理。控制通道见 ctl.go。
package engine

import (
	"bdpanmanager/internal/lockfile"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"bdpanmanager/internal/notify"
	"bdpanmanager/internal/store"
)

// Config 一次引擎运行的全部输入（由 GUI / headless 从 store 构造）
type Config struct {
	TaskID      string
	Name        string
	ShareURL    string
	LocalDir    string
	StagingRoot string
	StateDir    string
	LogFile     string
	LockDir     string // 锁文件目录（XDG_RUNTIME_DIR）
	BPanPath    string
	Notify      bool
	RefreshOnly bool // 只刷新清单入队，不下载（空闲时的“刷新同步源”）

	// GetPrefs 动态读取任务偏好（勾选/筛选可被 GUI/headless 随时修改）；
	// 为 nil 时只读一次初始偏好。
	GetPrefs func() Prefs
}

// Logger 双写日志文件与标准输出（对应 v1.0 的 tee -a）
type Logger struct {
	f *os.File
}

func NewLogger(logFile string) *Logger {
	l := &Logger{}
	if logFile != "" {
		_ = os.MkdirAll(filepath.Dir(logFile), 0o755)
		// 简单轮转：超过 10MB 换成 .1（覆盖更旧的），防止长期运行的失败重试
		// 循环把日志撑到不限大
		if fi, err := os.Stat(logFile); err == nil && fi.Size() > 10<<20 {
			_ = os.Rename(logFile, logFile+".1")
		}
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			l.f = f
		}
	}
	return l
}

func (l *Logger) Log(format string, a ...interface{}) {
	line := fmt.Sprintf("[%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
	fmt.Print(line)
	if l.f != nil {
		_, _ = l.f.WriteString(line)
	}
}

func (l *Logger) Close() {
	if l.f != nil {
		_ = l.f.Close()
	}
}

// Run 执行一轮同步；返回进程退出码（0 正常 / 1 失败或致命）。
// ctx 取消（SIGTERM/systemd 停止）时中断当前下载、保存队列后返回 -1。
func Run(ctx context.Context, cfg Config) int {
	log := NewLogger(cfg.LogFile)
	defer log.Close()

	if os.Getenv("INVOCATION_ID") != "" {
		log.Log("等待网络连接百度网盘")
		if err := waitForNetwork(ctx, 2*time.Minute); err != nil {
			log.Log("网络尚未就绪: %v", err)
			return 1
		}
	}

	taskLock, ok, _ := lockfile.Try(filepath.Join(cfg.LockDir, "bdpan-sync-"+cfg.TaskID+".lock"))
	if !ok {
		log.Log("本任务上一轮尚未完成，本轮跳过（同一任务不并行）")
		writeState(cfg, "skipped", "上一轮未完成")
		return 0
	}
	defer taskLock.Release()
	globalLock, ok, _ := lockfile.Try(filepath.Join(cfg.LockDir, "bdpan-sync-global.lock"))
	if !ok {
		log.Log("另一个同步任务正在运行，本轮跳过（同一时间仅允许一个同步）")
		writeState(cfg, "skipped", "其他同步运行中")
		return 0
	}
	defer globalLock.Release()

	if _, err := os.Stat(cfg.BPanPath); err != nil {
		log.Log("[ERROR] 找不到可执行文件 BaiduPCS-Go: %s", cfg.BPanPath)
		writeState(cfg, "error", "BaiduPCS-Go 不存在")
		return 1
	}
	bp := &BPan{Bin: cfg.BPanPath}
	defer bp.ResetCD()

	if err := bp.QuotaOK(ctx); err != nil {
		log.Log("[ERROR] %s", err)
		writeState(cfg, "error", err.Error())
		notifySend(cfg, "❌ 同步失败: "+cfg.Name, err.Error())
		return 1
	}
	if err := os.MkdirAll(cfg.LocalDir, 0o755); err != nil {
		log.Log("[ERROR] 本地目录创建失败: %v", err)
		writeState(cfg, "error", "本地目录创建失败")
		return 1
	}

	queue, err := LoadQueue(cfg.StateDir, cfg.TaskID)
	if err != nil {
		queue = &Queue{TaskID: cfg.TaskID}
	}
	if n := queue.RecoverActive(); n > 0 {
		log.Log("恢复：上轮中断的 %d 个文件重回队列（断点续传）", n)
	}
	prefs := cfg.getPrefs()

	mode := "同步"
	if cfg.RefreshOnly {
		mode = "刷新清单"
	}
	log.Log("════ 任务 %s %s开始 (%s 模式) ════", cfg.Name, mode, prefs.OverwriteMode)
	if !cfg.RefreshOnly {
		writeState(cfg, "start", "同步开始")
		notifySend(cfg, "🔄 开始同步: "+cfg.Name, "策略: "+prefs.OverwriteMode)
	}

	eng := &runner{cfg: cfg, bp: bp, log: log, queue: queue}

	// 每轮启动都先刷新清单（转存 + 清单合并），再进入下载：上游可能随时放新文件，
	// 恢复旧队列（boot 自启 / 崩溃重试 / 断点续跑）前同样要刷新，否则会漏掉
	// 上轮之后新增的文件。刷新失败但既有队列还有可传项时降级续传。
	// RefreshOnly 只刷新不下载。
	refreshErr := eng.refreshRound(ctx, &prefs)
	if refreshErr != nil {
		if ctx.Err() != nil {
			// 被 systemd stop / Ctrl-C 中断：不是失败，也别弹"同步失败"通知
			log.Log("任务被中断（%v），队列已保存", refreshErr)
			writeState(cfg, "end", "已中断（队列已保存）")
			return 0
		}
		if eng.queue.Pickable(prefs) == nil {
			log.Log("[ERROR] %s", refreshErr)
			writeState(cfg, "error", refreshErr.Error())
			notifySend(cfg, "❌ 同步失败: "+cfg.Name, refreshErr.Error())
			return 1
		}
		log.Log("[WARN] 清单刷新失败：%v（用既有队列续传）", refreshErr)
	}
	if cfg.RefreshOnly {
		st := eng.queue.Stats2(prefs)
		log.Log("清单刷新完成：共 %d 文件，待同步 %d（新增已入队，staging 保留待下载）",
			st.Total, st.Pending)
		writeState(cfg, "end", fmt.Sprintf("清单已刷新：待同步 %d", st.Pending))
		eng.saveQueue()
		return 0
	}

	rc := eng.downloadLoop(ctx, &prefs)

	// 收尾：镜像清理 + staging 清理 + 状态
	eng.finalize(ctx, prefs, rc)
	if rc == -1 {
		// 主动停止/取消属于正常结束：返回 0，避免 systemd 记成 exit-code、
		// GUI 把"我点了停止"显示成"上次运行失败"
		return 0
	}
	return rc
}

// ---------- 内部执行器 ----------

type runner struct {
	cfg   Config
	bp    *BPan
	log   *Logger
	queue *Queue

	lastManifest    []ManifestEntry // 本轮清单（镜像清理用）
	manifestTrusted bool            // 本轮清单是否完整（不完整则禁止镜像删除）
	lastQueueSave   time.Time
	lastProgLog     map[string]time.Time // 每文件进度日志节流
	paused          bool
	refreshWanted   bool
	preemptWanted   bool
}

func (c Config) getPrefs() Prefs {
	if c.GetPrefs == nil {
		return Prefs{}
	}
	return c.GetPrefs()
}

// progressState 下载进度中转：drain goroutine 只写这里，主循环取走再落到队列，
// 保证 FileEntry 只被一个 goroutine 修改（见 downloadOne）。
type progressState struct {
	mu    sync.Mutex
	pct   float64
	speed string
	fresh bool
}

func (p *progressState) set(pct float64, speed string) {
	p.mu.Lock()
	p.pct, p.speed, p.fresh = pct, speed, true
	p.mu.Unlock()
}

func (p *progressState) take() (float64, string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pct, speed, fresh := p.pct, p.speed, p.fresh
	p.fresh = false
	return pct, speed, fresh
}

// refreshRound 转存分享到新 staging 并把清单并入队列
func (r *runner) refreshRound(ctx context.Context, prefs *Prefs) error {
	ts := time.Now().Format("20060102-150405")
	staging := strings.TrimSuffix(r.cfg.StagingRoot, "/") + "/run-" + ts
	r.log.Log("刷新同步源 -> %s", staging)
	if !r.cfg.RefreshOnly {
		writeState(r.cfg, "refreshing", "转存分享中")
	}
	_ = r.bp.Mkdir(ctx, r.cfg.StagingRoot)
	if err := r.bp.Mkdir(ctx, staging); err != nil {
		return err
	}
	if err := r.bp.CD(ctx, staging); err != nil {
		return err
	}
	if _, err := r.bp.Transfer(ctx, r.cfg.ShareURL); err != nil {
		r.bp.RM(ctx, staging)
		return err
	}
	r.log.Log("转存成功 -> %s", staging)
	if !r.cfg.RefreshOnly {
		writeState(r.cfg, "transfer_ok", "转存完成，准备下载")
	}
	prevCount := r.queue.PrevManifest
	w := &Walker{List: func(dir string) ([]RawRow, error) {
		out, err := r.bp.LS(ctx, dir)
		if err != nil {
			return nil, err
		}
		return ParseLSL(out), nil
	}}
	mf, err := w.Walk(staging)
	if err != nil {
		r.bp.RM(ctx, staging) // 转存成功但列举失败：清掉 staging，避免重试轮次在网盘堆积
		return fmt.Errorf("远端清单解析失败: %w", err)
	}
	r.lastManifest = mf
	// 镜像删除的安全闸门：清单不完整（子树列举失败 / 条目数骤降）时一律不清本地
	// —— 否则一次风控或半途失败的转存就会把本地好文件删掉。
	r.manifestTrusted = len(w.Failed) == 0 && !manifestShrank(prevCount, len(mf))
	if !r.manifestTrusted {
		if len(w.Failed) > 0 {
			r.log.Log("[WARN] %d 个目录列举失败：%s；本轮跳过镜像清理",
				len(w.Failed), strings.Join(w.Failed, ", "))
		} else {
			r.log.Log("[WARN] 清单条目从 %d 骤降到 %d，疑似转存不完整；本轮跳过镜像清理",
				prevCount, len(mf))
		}
	}
	added, changed := r.queue.MergeManifest(mf, MergeOptions{
		Staging: staging, Prefs: *prefs, Local: r.cfg.LocalDir,
	})
	r.queue.PrevManifest = len(mf)
	r.saveQueue()
	r.log.Log("清单合并：新增 %d，状态变更 %d，清单共 %d 项", added, changed, len(mf))
	return nil
}

// downloadLoop 逐文件下载直到队列空 / 暂停后恢复取消 / ctx 取消
func (r *runner) downloadLoop(ctx context.Context, prefs *Prefs) int {
	failures := 0
	r.lastProgLog = map[string]time.Time{}
	for {
		if ctx.Err() != nil {
			return -1
		}
		// 文件间隙也处理控制指令：否则 pause/refresh 只有在"下一个文件开始后的
		// 第一次 tick"才生效，队列恰好空时请求会被拖到下一轮
		for _, op := range DrainCtl(r.cfg.StateDir, r.cfg.TaskID) {
			r.applyCtl(op, prefs)
		}
		if r.paused {
			writeState(r.cfg, "paused", "已暂停（等待恢复）")
			if !r.waitResume(ctx) {
				return -1
			}
			writeState(r.cfg, "downloading", "已恢复")
		}
		if r.refreshWanted {
			r.refreshWanted = false
			if err := r.refreshRound(ctx, prefs); err != nil {
				r.log.Log("[WARN] 运行中刷新失败：%v（继续既有队列）", err)
			}
		}
		// 每个文件开始前重读偏好（勾选/筛选可能已被修改）
		if r.cfg.GetPrefs != nil {
			*prefs = r.cfg.GetPrefs()
			if n := r.queue.ReapplyFilters(*prefs); n > 0 {
				r.log.Log("筛选条件变化：%d 项状态重估", n)
				r.saveQueue()
			}
		}
		entry := r.queue.Pickable(*prefs)
		if entry == nil {
			if r.queue.HasWork() {
				r.log.Log("剩余待同步文件均未勾选或被过滤，本轮结束")
			}
			break
		}
		outcome := r.downloadOne(ctx, prefs, entry)
		switch outcome {
		case outcomeDone:
			entry.Status = StatusDone
			entry.Progress = 1
			entry.Speed = ""
			entry.DoneAt = time.Now().Format("2006-01-02 15:04:05")
			entry.Error = ""
		case outcomeFailed:
			entry.Status = StatusFailed
			entry.Speed = ""
			failures++
		case outcomePreempted, outcomePaused:
			entry.Status = StatusPending // 回队，断点由续传标记接管
			entry.Speed = ""
		case outcomeCanceled:
			entry.Status = StatusPending
			entry.Speed = ""
			r.saveQueue()
			return -1
		case outcomeMissing:
			entry.Status = StatusFailed
			if entry.Error == "" {
				entry.Error = "远端路径不存在"
			}
			entry.Speed = ""
			failures++
		}
		r.saveQueue()
	}
	if failures > 0 {
		writeState(r.cfg, "error", fmt.Sprintf("%d 个文件下载失败（已标记，可重试）", failures))
	} else {
		st := r.queue.Stats2(*prefs)
		writeState(r.cfg, "downloading", fmt.Sprintf("下载完成 %d/%d", st.Done, st.Total))
	}
	if failures > 0 {
		return 1
	}
	return 0
}

type dlOutcome int

const (
	outcomeDone dlOutcome = iota
	outcomeFailed
	outcomePreempted
	outcomePaused
	outcomeCanceled
	outcomeMissing
)

// downloadOne 下载单个文件：进度流解析 + ctl 轮询（含抢占）
func (r *runner) downloadOne(ctx context.Context, prefs *Prefs, entry *FileEntry) dlOutcome {
	remote := entry.Staging + "/" + entry.Path
	saveto := filepath.Join(r.cfg.LocalDir, filepath.Dir(entry.Path))
	if filepath.Dir(entry.Path) == "." {
		saveto = r.cfg.LocalDir
	}
	entry.Status = StatusActive
	entry.Progress = 0
	entry.Error = ""
	r.saveQueue()
	writeState2(r.cfg, "downloading", "↓ "+entry.Path, entry)
	r.log.Log("开始下载 %s (%s)", entry.Path, entry.SizeH)

	// 进度由 drain goroutine 解析、主循环落盘：队列只允许主 goroutine 修改，
	// 否则与 applyCtl 的 saveQueue（marshal 整份队列）并发会写坏 JSON。
	var prog progressState
	onSeg := func(seg string) {
		if dl, total, speed, ok := ParseProgress(seg); ok && total > 0 {
			prog.set(float64(dl)/float64(total), speed)
		}
	}
	var proc *DownloadProc
	var err error
	proc, err = r.bp.StartDownload(onSeg, remote, saveto, true)
	if err != nil {
		entry.Error = "启动下载失败: " + err.Error()
		return outcomeFailed
	}

	lastSave := time.Now()
	// applyProgress 把最新进度落到队列/心跳/日志（节流 2s / 15s，同 v1.0）
	applyProgress := func() {
		pct, speed, ok := prog.take()
		if !ok {
			return
		}
		entry.Progress, entry.Speed = pct, speed
		if time.Since(lastSave) > 2*time.Second {
			lastSave = time.Now()
			r.saveQueue()
			writeState2(r.cfg, "downloading", fmt.Sprintf("↓ %s %.0f%%", entry.Path, pct*100), entry)
		}
		if t, ok := r.lastProgLog[entry.Path]; !ok || time.Since(t) > 15*time.Second {
			r.lastProgLog[entry.Path] = time.Now()
			r.log.Log("↓ %s %d%% %s", entry.Path, int(pct*100), speed)
		}
	}

	preempt := false
	tick := time.NewTicker(700 * time.Millisecond)
	defer tick.Stop()
	for !proc.Done() {
		select {
		case <-ctx.Done():
			proc.Interrupt()
			r.waitProc(proc, 8*time.Second)
			entry.Error = "已取消"
			return outcomeCanceled
		case <-tick.C:
			applyProgress()
			for _, op := range DrainCtl(r.cfg.StateDir, r.cfg.TaskID) {
				r.applyCtl(op, prefs)
			}
			if r.preemptWanted {
				r.preemptWanted = false
				higher := r.queue.Pickable(*prefs)
				if higher != nil && higher.Prio > entry.Prio {
					preempt = true
				}
			}
			if preempt || r.paused {
				reason := "抢占"
				if !preempt {
					reason = "暂停"
				}
				r.log.Log("中断当前下载 %s（%s），断点已保存", entry.Path, reason)
				proc.Interrupt()
				r.waitProc(proc, 8*time.Second)
				if preempt {
					return outcomePreempted
				}
				return outcomePaused
			}
		}
	}
	out, _ := proc.Wait()
	applyProgress() // 落最后一段进度
	localPath := filepath.Join(saveto, filepath.Base(entry.Path))
	switch oc, msg := JudgeOutcome(out); oc {
	case OutcomeOK:
		// BaiduPCS-Go 对"远端路径不存在"不打印任何标记、退出码仍为 0（只打一句
		// "下载结束, 数据总量: 0B"），只能以本地结果兜底判定。
		if _, err := os.Stat(localPath); err != nil {
			entry.Error = "下载结束但未生成本地文件（远端路径可能已不存在）"
			r.log.Log("[WARN] %s 未生成本地文件，按失败处理", entry.Path)
			return outcomeMissing
		}
		if _, err := os.Stat(localPath + DownloadingSuffix); err == nil {
			entry.Error = "下载未完成（断点文件仍存在）"
			r.log.Log("[WARN] %s 断点文件仍存在，按未完成处理", entry.Path)
			return outcomeFailed
		}
		r.log.Log("完成 %s", entry.Path)
		return outcomeDone
	case OutcomeMissing:
		entry.Error = msg
		return outcomeMissing
	case OutcomeFailed:
		entry.Error = msg
		r.log.Log("[WARN] %s 下载失败: %s", entry.Path, msg)
		return outcomeFailed
	default:
		entry.Error = msg
		r.log.Log("[WARN] %s 输出无成败标记，按失败处理", entry.Path)
		return outcomeFailed
	}
}

// applyCtl 执行一条控制指令
func (r *runner) applyCtl(op CtlOp, prefs *Prefs) {
	switch op.Op {
	case CtlRefresh:
		r.refreshWanted = true
		r.log.Log("收到指令：刷新同步源（当前文件完成后执行）")
	case CtlPrioritize:
		n := r.queue.Boost(op.Paths)
		r.log.Log("收到指令：优先同步 %d 个文件", n)
		r.saveQueue()
		if op.Preempt {
			r.preemptWanted = true
		}
	case CtlUnprio:
		n := r.queue.ClearPrio(op.Paths)
		if len(op.Paths) == 0 {
			r.log.Log("收到指令：清空全部优先级（%d 个标记）", n)
		} else {
			r.log.Log("收到指令：取消选中文件的优先同步（清除 %d 个标记）", n)
		}
		r.saveQueue()
	case CtlSelect:
		r.log.Log("收到指令：勾选/筛选已变化")
		if prefs != nil && r.cfg.GetPrefs != nil {
			*prefs = r.cfg.GetPrefs()
		}
		if n := r.queue.ReapplyFilters(r.cfg.getPrefs()); n > 0 {
			r.log.Log("筛选重估：%d 项", n)
		}
		r.saveQueue()
	case CtlPause:
		r.paused = true
	case CtlResume:
		r.paused = false
	case CtlRetry:
		n := r.queue.RetryFailed(op.Paths)
		r.log.Log("收到指令：重试 %d 个失败文件", n)
		r.saveQueue()
	}
}

// waitResume 暂停中轮询 ctl 等待恢复；ctx 取消返回 false
func (r *runner) waitResume(ctx context.Context) bool {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
			for _, op := range DrainCtl(r.cfg.StateDir, r.cfg.TaskID) {
				if op.Op == CtlResume {
					r.paused = false
					return true
				}
				r.applyCtl(op, nil) // 暂停期间也接受 refresh/优先级等
			}
		}
	}
}

func (r *runner) waitProc(p *DownloadProc, grace time.Duration) {
	deadline := time.After(grace)
	for !p.Done() {
		select {
		case <-deadline:
			p.Kill()
			<-p.done
			return
		default:
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// finalize 镜像清理 + staging 清理 + 终态
func (r *runner) finalize(ctx context.Context, prefs Prefs, rc int) {
	if rc == -1 {
		r.log.Log("════ 任务 %s 被中断（队列已保存，下轮续传） ════", r.cfg.Name)
		return
	}
	st := r.queue.Stats2(prefs)
	if prefs.DeleteLocal && len(r.lastManifest) > 0 {
		if r.manifestTrusted {
			r.mirrorCleanup()
		} else {
			r.log.Log("[WARN] 清单不完整，跳过镜像删除（本地文件全部保留）")
		}
	}
	for _, s := range r.queue.UnusedStagings() {
		r.log.Log("清理网盘 staging %s", s)
		r.bp.RM(ctx, s)
		r.queue.ForgetStaging(s)
	}
	r.saveQueue()
	if rc == 0 {
		msg := fmt.Sprintf("同步完成：%d/%d 文件最新", st.Done, st.Total)
		r.log.Log("════ 任务 %s 完成 ════", r.cfg.Name)
		writeState(r.cfg, "end", msg)
		notifySend(r.cfg, "✅ 同步完成: "+r.cfg.Name, msg)
	} else {
		msg := fmt.Sprintf("%d 个文件下载失败（可在文件列表中重试）", st.Failed)
		r.log.Log("════ 任务 %s 结束（%s） ════", r.cfg.Name, msg)
		notifySend(r.cfg, "❌ 部分失败: "+r.cfg.Name, msg)
	}
}

// manifestShrank 清单条目数骤降（不足上一轮的一半）视为不可信：多半是转存失败
// 或分享被临时改动，而不是用户真的删掉了大半文件。条目少时不判断。
func manifestShrank(prev, now int) bool {
	return prev >= 4 && now*2 < prev
}

// mirrorCleanup 删除网盘已不存在的本地文件（清单完整才执行，同 v1.0 安全语义）
func (r *runner) mirrorCleanup() {
	remote := map[string]bool{}
	for _, m := range r.lastManifest {
		remote[m.Path] = true
	}
	var locals []string
	filepath.Walk(r.cfg.LocalDir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			if rel, err := filepath.Rel(r.cfg.LocalDir, p); err == nil {
				locals = append(locals, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	sort.Strings(locals)
	n := 0
	for _, rel := range locals {
		if !remote[rel] {
			if os.Remove(filepath.Join(r.cfg.LocalDir, rel)) == nil {
				r.log.Log("镜像删除: %s", rel)
				n++
			}
		}
	}
	if n > 0 {
		r.log.Log("镜像清理完成：删除 %d 个本地文件", n)
		// 清空目录
		dirs := map[string]bool{}
		for _, rel := range locals {
			if !remote[rel] {
				for d := filepath.Dir(rel); d != "." && d != "/"; d = filepath.Dir(d) {
					dirs[d] = true
				}
			}
		}
		var list []string
		for d := range dirs {
			list = append(list, d)
		}
		sort.Sort(sort.Reverse(sort.StringSlice(list)))
		for _, d := range list {
			_ = os.Remove(filepath.Join(r.cfg.LocalDir, d))
		}
	} else {
		r.log.Log("镜像清理：本地无多余文件")
	}
}

func (r *runner) saveQueue() {
	_ = r.queue.Save(r.cfg.StateDir)
	r.lastQueueSave = time.Now()
}

// Stats2 全队列统计（含勾选信息）
func (q *Queue) Stats2(prefs Prefs) Stats {
	var s Stats
	for _, f := range q.Files {
		s.Add(f, SelectedFor(prefs.Deselected, prefs.Reselected, f.Path))
	}
	return s
}

// RetryFailed 失败条目重回队列；paths 为空则全部
func (q *Queue) RetryFailed(paths []string) int {
	set := map[string]bool{}
	for _, p := range paths {
		set[strings.Trim(p, "/")] = true
	}
	n := 0
	for _, f := range q.Files {
		if f.Status == StatusFailed && (len(set) == 0 || set[f.Path]) {
			f.Status = StatusPending
			f.Progress, f.Error = 0, ""
			n++
		}
	}
	return n
}

// ---------- 状态心跳 ----------

func writeState(cfg Config, phase, msg string) { writeState2(cfg, phase, msg, nil) }

func writeState2(cfg Config, phase, msg string, entry *FileEntry) {
	ts := store.TaskState{
		TaskID: cfg.TaskID, Phase: phase, Time: time.Now().Format("2006-01-02 15:04:05"),
		Message: strings.TrimSpace(msg),
	}
	if entry != nil && entry.Speed != "" {
		ts.Speed = entry.Speed
	}
	b, err := json.Marshal(ts)
	if err != nil {
		return
	}
	p := filepath.Join(cfg.StateDir, "task-"+cfg.TaskID+".json")
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p+".tmp", b, 0o644)
	_ = os.Rename(p+".tmp", p)
}

func notifySend(cfg Config, title, body string) {
	if !cfg.Notify {
		return
	}
	_ = notify.Send(title, body, 10000)
}
