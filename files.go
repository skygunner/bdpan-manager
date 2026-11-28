// files.go —— GUI 绑定：文件列表视图（树、勾选、优先、筛选、刷新源）
// 控制逻辑统一在 internal/taskctl（与 headless / TUI 同一套语义）。
package main

import (
	"bdpanmanager/internal/deploy"
	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/taskctl"
)

// FilesView 文件列表（树形，含聚合统计与勾选状态）
type FilesView struct {
	TaskID     string           `json:"task_id"`
	Round      int              `json:"round"`
	UpdatedAt  string           `json:"updated_at"`
	Tree       *engine.TreeNode `json:"tree"`
	Stats      engine.Stats     `json:"stats"`
	IncludeExt []string         `json:"include_ext"`
	ExcludeExt []string         `json:"exclude_ext"`
	HasQueue   bool             `json:"has_queue"`
	Empty      bool             `json:"empty"` // 尚无清单（第一次同步前）
}

// GetTaskFiles 读取任务文件队列的树形视图
func (a *App) GetTaskFiles(id string) FilesView {
	v := FilesView{TaskID: id, IncludeExt: []string{}, ExcludeExt: []string{}}
	t, ok := a.store.Task(id)
	if !ok {
		return v
	}
	v.IncludeExt, v.ExcludeExt = t.IncludeExt, t.ExcludeExt
	q, err := engine.LoadQueue(a.paths.StateDir, id)
	if err != nil || len(q.Files) == 0 {
		v.Empty = true
		v.Tree = &engine.TreeNode{Name: "", Path: "", IsDir: true}
		return v
	}
	prefs := deploy.PrefsFromTask(t)
	v.HasQueue = true
	v.Round, v.UpdatedAt = q.Round, q.UpdatedAt
	v.Stats = q.Stats2(prefs)
	v.Tree = engine.BuildTree(q.Files, prefs)
	return v
}

// CtlRequest 前端控制请求
type CtlRequest struct {
	Op      string   `json:"op"` // refresh|prioritize|unprio|select|filters|retry|pause|resume|start|stop
	Paths   []string `json:"paths,omitempty"`
	Path    string   `json:"path,omitempty"`
	On      *bool    `json:"on,omitempty"`
	Preempt bool     `json:"preempt,omitempty"`
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

// TaskCtl 统一控制入口（运行中走 ctl 文件，空闲直接改队列/偏好）
func (a *App) TaskCtl(id string, req CtlRequest) (string, error) {
	msg, err := taskctl.Exec(a.paths, a.store, id, taskctl.Request{
		Op: req.Op, Paths: req.Paths, Path: req.Path, On: req.On,
		Preempt: req.Preempt, Include: req.Include, Exclude: req.Exclude,
	})
	if err == nil {
		a.pushSnapshot() // 勾选/优先级等变更立即推给前端，不等 2s tick
	}
	return msg, err
}
