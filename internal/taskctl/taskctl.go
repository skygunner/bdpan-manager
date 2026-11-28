// Package taskctl 统一“文件队列控制”入口：GUI 绑定、headless 子命令与 TUI 共用。
// 语义：任务运行中（引擎持任务 flock，见 Running）→ 写 ctl 文件由引擎在文件间隙
// 执行；空闲 → 直接改队列/偏好并落盘。刷新源在空闲时于本进程后台跑 RefreshOnly。
package taskctl

import (
	"context"
	"fmt"
	"sync"
	"time"

	"bdpanmanager/internal/deploy"
	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/lockfile"
	"bdpanmanager/internal/store"
	"bdpanmanager/internal/sysd"
)

// Request 控制请求（与 GUI 的 CtlRequest 同构）
type Request struct {
	Op      string // refresh|prioritize|unprio|select|filters|retry|pause|resume|start|stop
	Paths   []string
	Path    string
	On      *bool
	Preempt bool
	Include []string
	Exclude []string
}

var localRuns sync.Map // task id → 本进程内跑的 refresh 引擎

// Running 任务是否在运行。判据是引擎自己持有的任务 flock（`Run` 全程持有）：
// 不依赖 systemd，因而 Docker / cron / 手工 `sync` 起的同步同样能识别；锁可即时
// 探测，也比查 systemctl 便宜。
func Running(id string) bool {
	if _, ok := localRuns.Load(id); ok {
		return true // 本进程刚起后台 refresh，引擎还没拿到锁的瞬间
	}
	return lockHeld(deploy.LockFile(id))
}

// lockHeld 尝试非阻塞拿锁：拿不到说明有引擎正在跑
func lockHeld(path string) bool { return lockfile.Held(path) }

// Exec 执行控制操作，返回给用户看的结果消息
func Exec(paths deploy.Paths, st *store.Store, id string, req Request) (string, error) {
	t, ok := st.Task(id)
	if !ok {
		return "", fmt.Errorf("任务不存在")
	}
	running := Running(id)

	switch req.Op {
	case "select":
		if req.Path == "" || req.On == nil {
			return "", fmt.Errorf("select 需要 path 与 on")
		}
		on := *req.On
		msg := req.Path + " 已" + map[bool]string{true: "勾选", false: "取消勾选"}[on]
		err := st.UpdateTaskPrefs(id, func(tt *store.Task) {
			tt.Deselected, tt.Reselected = engine.ToggleSelection(
				tt.Deselected, tt.Reselected, req.Path, on)
		})
		if err != nil {
			return "", err
		}
		if running {
			_ = engine.AppendCtl(paths.StateDir, id, engine.CtlOp{Op: engine.CtlSelect})
		}
		return msg, nil

	case "filters":
		inc, exc := engine.NormExtList(req.Include), engine.NormExtList(req.Exclude)
		if err := st.UpdateTaskPrefs(id, func(tt *store.Task) {
			tt.IncludeExt, tt.ExcludeExt = inc, exc
		}); err != nil {
			return "", err
		}
		msg := fmt.Sprintf("筛选已更新：仅同步 %v / 排除 %v", inc, exc)
		if len(inc) == 0 {
			msg = fmt.Sprintf("筛选已更新：排除 %v（不限类型）", exc)
		}
		// 重估要用更新后的任务（重新读取，避免旧筛选条件）
		fresh, _ := st.Task(id)
		if running {
			_ = engine.AppendCtl(paths.StateDir, id, engine.CtlOp{Op: engine.CtlSelect})
			return msg, nil
		}
		_, _, _ = editQueue(paths, id, func(q *engine.Queue) (string, error) {
			if n := q.ReapplyFilters(deploy.PrefsFromTask(fresh)); n > 0 {
				_ = q.Save(paths.StateDir)
			}
			return "", nil
		}) // 拿不到锁说明引擎刚启动：它会用 H1 修复后的 GetPrefs 重读新偏好，无需补偿
		return msg, nil

	case "prioritize":
		if len(req.Paths) == 0 {
			return "", fmt.Errorf("prioritize 需要 paths")
		}
		runningPath := func() (string, error) {
			_ = engine.AppendCtl(paths.StateDir, id, engine.CtlOp{
				Op: engine.CtlPrioritize, Paths: req.Paths, Preempt: req.Preempt})
			if req.Preempt {
				return "已插队：中断当前文件，立即开始选中文件", nil
			}
			return "已排到队首（当前文件完成后开始）", nil
		}
		if running {
			return runningPath()
		}
		if locked, msg, err := editQueue(paths, id, func(q *engine.Queue) (string, error) {
			n := q.Boost(req.Paths)
			if err := q.Save(paths.StateDir); err != nil {
				return "", err
			}
			return fmt.Sprintf("已把 %d 个文件排到队首（下次同步最先行）", n), nil
		}); !locked {
			return runningPath() // 检查与加锁之间引擎启动了 → 改走运行路径
		} else if err != nil {
			return "", err
		} else {
			return msg, nil
		}

	case "unprio":
		// paths 为空 = 清空全部；否则只取消选中文件的优先同步
		runningPath := func() (string, error) {
			_ = engine.AppendCtl(paths.StateDir, id, engine.CtlOp{Op: engine.CtlUnprio, Paths: req.Paths})
			if len(req.Paths) == 0 {
				return "已清空全部优先级", nil
			}
			return fmt.Sprintf("已取消 %d 个选中文件的优先同步", len(req.Paths)), nil
		}
		if running {
			return runningPath()
		}
		if locked, msg, err := editQueue(paths, id, func(q *engine.Queue) (string, error) {
			n := q.ClearPrio(req.Paths)
			if err := q.Save(paths.StateDir); err != nil {
				return "", err
			}
			if len(req.Paths) == 0 {
				return fmt.Sprintf("已清空全部优先级（%d 个标记）", n), nil
			}
			return fmt.Sprintf("已取消选中文件的优先同步（清除 %d 个标记）", n), nil
		}); !locked {
			return runningPath()
		} else if err != nil {
			return "", err
		} else {
			return msg, nil
		}

	case "retry":
		runningPath := func() (string, error) {
			_ = engine.AppendCtl(paths.StateDir, id,
				engine.CtlOp{Op: engine.CtlRetry, Paths: req.Paths})
			return "已通知引擎重试失败文件", nil
		}
		if running {
			return runningPath()
		}
		if locked, msg, err := editQueue(paths, id, func(q *engine.Queue) (string, error) {
			n := q.RetryFailed(req.Paths)
			if err := q.Save(paths.StateDir); err != nil {
				return "", err
			}
			return fmt.Sprintf("已把 %d 个失败文件排回队列", n), nil
		}); !locked {
			return runningPath()
		} else if err != nil {
			return "", err
		} else {
			return msg, nil
		}

	case "pause", "resume":
		if !running {
			return "任务未在运行", nil
		}
		_ = engine.AppendCtl(paths.StateDir, id, engine.CtlOp{Op: req.Op})
		if req.Op == "pause" {
			return "已发送暂停指令（当前文件断点保存后暂停）", nil
		}
		return "已发送恢复指令", nil

	case "refresh":
		if running {
			_ = engine.AppendCtl(paths.StateDir, id, engine.CtlOp{Op: engine.CtlRefresh})
			return "已通知引擎刷新同步源（当前文件完成后转存新文件并入队）", nil
		}
		return RefreshAsync(paths, st, t)

	case "start":
		if err := sysd.Start(scopeFor(st, t), deploy.UnitName(id)+".service"); err != nil {
			return "", err
		}
		return "已触发同步（10 秒内开始）", nil

	case "stop":
		if err := sysd.Stop(scopeFor(st, t), deploy.UnitName(id)+".service"); err != nil {
			return "", err
		}
		return "已停止（当前文件断点保存，下次续传）", nil

	default:
		return "", fmt.Errorf("未知操作: %s", req.Op)
	}
}

// scopeFor 任务部署层级（老任务无记录时回退当前设置）
func scopeFor(st *store.Store, t store.Task) string {
	if t.Scope == deploy.ScopeUser || t.Scope == deploy.ScopeSystem {
		return t.Scope
	}
	if st.Settings().TimerScope == deploy.ScopeSystem {
		return deploy.ScopeSystem
	}
	return deploy.ScopeUser
}

// editQueue 空闲态直改队列：全程持有任务 flock，消除"判定空闲后引擎恰好启动"
// 的丢更新竞态（引擎在 Run 里先拿同一把锁才开始干活）。locked=false 表示没拿到锁。
func editQueue(paths deploy.Paths, id string, fn func(q *engine.Queue) (string, error)) (bool, string, error) {
	lockPath := deploy.LockFile(id)
	guard, ok, err := lockfile.Try(lockPath)
	if err != nil || !ok {
		return false, "", nil
	}
	defer guard.Release()
	q, err := engine.LoadQueue(paths.StateDir, id)
	if err != nil {
		return true, "", err
	}
	msg, err := fn(q)
	return true, msg, err
}

// RefreshAsync 空闲时在本进程内跑 RefreshOnly（转存 + 清单入队，不下载）
func RefreshAsync(paths deploy.Paths, st *store.Store, t store.Task) (string, error) {
	if _, busy := localRuns.LoadOrStore(t.ID, true); busy {
		return "刷新已在进行中", nil
	}
	go func() {
		defer localRuns.Delete(t.ID)
		s := st.Settings()
		cfg := deploy.EngineConfig(paths, st, t, s)
		cfg.RefreshOnly = true
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		_ = engine.Run(ctx, cfg)
	}()
	return "刷新已开始：转存分享并生成清单（稍后刷新列表查看）", nil
}
