// files.go —— headless 文件列表管理子命令：files / refresh / prio / select /
// filter / pause / resume（控制逻辑统一在 internal/taskctl，与 GUI / TUI 同一套）
package headless

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/rivo/uniseg"

	"bdpanmanager/internal/deploy"
	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/store"
	"bdpanmanager/internal/taskctl"
)

// pickTask 按 id 或名称（精确/模糊）挑选任务
func pickTask(app *App, sel string) (store.Task, error) {
	for _, t := range app.store.Tasks() {
		if t.ID == sel || t.Name == sel {
			return t, nil
		}
	}
	for _, t := range app.store.Tasks() {
		if strings.Contains(t.Name, sel) {
			return t, nil
		}
	}
	return store.Task{}, fmt.Errorf("未找到任务: %s", sel)
}

func taskRunning(id string) bool { return taskctl.Running(id) }

// ---------- files ----------

func cmdFiles(app *App, args []string) int {
	fs := flag.NewFlagSet("files", flag.ContinueOnError)
	taskSel := fs.String("task", "", "任务 id 或名称")
	flat := fs.Bool("flat", false, "扁平清单（按下载优先顺序）")
	status := fs.String("status", "", "只显示该状态: pending|active|done|failed|filtered|removed")
	depth := fs.Int("depth", 2, "树状视图默认展开深度")
	expand := fs.Bool("expand", false, "展开全部")
	_ = fs.Parse(args)
	if *taskSel == "" {
		fmt.Fprintln(os.Stderr, "需要 --task <id|名称>")
		return 2
	}
	t, err := pickTask(app, *taskSel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	q, err := engine.LoadQueue(app.paths.StateDir, t.ID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "读取队列失败:", err)
		return 1
	}
	if len(q.Files) == 0 {
		fmt.Printf("(尚无文件清单；先跑一次 sync 或 `refresh --task %s`)\n", t.ID)
		return 0
	}
	prefs := deploy.PrefsFromTask(t)
	st := q.Stats2(prefs)
	fmt.Printf("任务 %s（%s） 第 %d 轮清单 · 更新于 %s\n", t.Name, t.ID, q.Round, q.UpdatedAt)
	fmt.Printf("共 %d 项：✓%d 完成 · ⇣%d 传输中 · ·%d 待同步 · ✗%d 失败 · ⊘%d 过滤 · ⊘%d 已移除",
		st.Total, st.Done, st.Active, st.Pending, st.Failed, st.Filtered, st.Removed)
	fmt.Printf("  [%.1f%% 按字节]\n", bytePct(st))
	if st.Unselected > 0 {
		fmt.Printf("其中 %d 个待同步文件未勾选（不会下载）\n", st.Unselected)
	}
	fmt.Println()
	if *flat || *status != "" {
		listFlat(q, prefs, *status)
		return 0
	}
	root := engine.BuildTree(q.Files, prefs)
	maxDepth := *depth
	if *expand {
		maxDepth = 1 << 30
	}
	printTree(root, 0, maxDepth)
	return 0
}

func bytePct(st engine.Stats) float64 {
	if st.BytesTotal <= 0 {
		return 0
	}
	return float64(st.BytesDone) / float64(st.BytesTotal) * 100
}

func statusMark(f *engine.FileEntry) string {
	switch f.Status {
	case engine.StatusDone:
		return "✓ 完成"
	case engine.StatusActive:
		pct := int(f.Progress * 100)
		if f.Speed != "" {
			return fmt.Sprintf("⇣ %d%% %s", pct, f.Speed)
		}
		return fmt.Sprintf("⇣ %d%%", pct)
	case engine.StatusFailed:
		return "✗ 失败 " + clipRunes(f.Error, 24)
	case engine.StatusFiltered:
		return "⊘ 已过滤"
	case engine.StatusRemoved:
		return "⊘ 源已删"
	default:
		return "· 等待"
	}
}

func pad(s string, w int) string {
	d := w - uniseg.StringWidth(s)
	if d <= 0 {
		return s
	}
	return s + strings.Repeat(" ", d)
}

// clipRunes 按字符数截断（按字节切会切坏中文）
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func listFlat(q *engine.Queue, prefs engine.Prefs, status string) {
	entries := make([]*engine.FileEntry, 0, len(q.Files))
	for _, f := range q.Files {
		if status == "" || f.Status == status {
			entries = append(entries, f)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		pi, pj := entries[i].Prio, entries[j].Prio
		if pi != pj {
			return pi > pj
		}
		return entries[i].Seq < entries[j].Seq
	})
	for _, f := range entries {
		sel := "☑"
		if !engine.SelectedFor(prefs.Deselected, prefs.Reselected, f.Path) {
			sel = "☐"
		}
		star := ""
		if f.Prio > 0 {
			star = " ⭐"
		}
		fmt.Printf("%s %s  %s  %s%s\n", sel, pad(f.Path, 44), pad(f.SizeH, 10), statusMark(f), star)
	}
}

func printTree(n *engine.TreeNode, level, maxDepth int) {
	if level > maxDepth {
		return
	}
	indent := strings.Repeat("  ", level)
	for _, c := range n.Children {
		if c.IsDir {
			box := "☑"
			if !c.Selected {
				box = "☐"
			}
			fmt.Printf("%s%s %s/  [%d/%d] %.0f%%%s\n", indent, box, c.Name,
				c.Stats.Done, c.Stats.Total, bytePct(c.Stats), dirNotes(c))
			printTree(c, level+1, maxDepth)
		} else {
			f := c.File
			box := "☑"
			if !c.Selected {
				box = "☐"
			}
			star := ""
			if f.Prio > 0 {
				star = " ⭐"
			}
			fmt.Printf("%s%s %s  %s  %s%s\n", indent, box, pad(c.Name, 40), pad(f.SizeH, 10), statusMark(f), star)
		}
	}
}

func dirNotes(n *engine.TreeNode) string {
	var parts []string
	if n.Stats.Active > 0 {
		parts = append(parts, fmt.Sprintf("⇣%d", n.Stats.Active))
	}
	if n.Stats.Failed > 0 {
		parts = append(parts, fmt.Sprintf("✗%d", n.Stats.Failed))
	}
	if n.Stats.Unselected > 0 {
		parts = append(parts, fmt.Sprintf("未勾选%d", n.Stats.Unselected))
	}
	if len(parts) == 0 {
		return ""
	}
	return "  (" + strings.Join(parts, " ") + ")"
}

// ---------- refresh ----------

func cmdRefresh(app *App, args []string) int {
	fs := flag.NewFlagSet("refresh", flag.ContinueOnError)
	taskSel := fs.String("task", "", "任务 id 或名称")
	_ = fs.Parse(args)
	t, err := needTask(app, *taskSel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if taskctl.Running(t.ID) {
		msg, err := taskctl.Exec(app.paths, app.store, t.ID, taskctl.Request{Op: "refresh"})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println("✓", msg)
		return 0
	}
	// 空闲：同步执行（CLI 场景用户等着看结果）
	s := app.store.Settings()
	cfg := deploy.EngineConfig(app.paths, app.store, t, s)
	cfg.RefreshOnly = true
	fmt.Println("刷新同步源（转存分享 + 生成清单，不下载）...")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	rc := engine.Run(ctx, cfg)
	if rc == 0 {
		if ph := app.statePhase(t.ID); ph == "skipped" {
			fmt.Println("⏭ 任务正在同步中，本轮跳过（可用 prio/select/filter/pause 指令控制运行中的引擎）")
			return 0
		}
		q, err := engine.LoadQueue(app.paths.StateDir, t.ID)
		if err != nil {
			fmt.Fprintln(os.Stderr, "读取队列失败:", err)
			return 1
		}
		st := q.Stats2(deploy.PrefsFromTask(t))
		fmt.Printf("✓ 清单已更新：共 %d 项，待同步 %d（下次 sync 继续）\n", st.Total, st.Pending)
	}
	return rc
}

// statePhase 读任务心跳状态
func (a *App) statePhase(id string) string {
	b, err := os.ReadFile(a.paths.StateDir + "/task-" + id + ".json")
	if err != nil {
		return ""
	}
	var st struct {
		Phase string `json:"phase"`
	}
	_ = json.Unmarshal(b, &st)
	return st.Phase
}

// ---------- prio / select / filter / pause / resume ----------

func splitPaths(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func execCtl(app *App, t store.Task, req taskctl.Request) int {
	msg, err := taskctl.Exec(app.paths, app.store, t.ID, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("✓", msg)
	return 0
}

func cmdPrio(app *App, args []string) int {
	fs := flag.NewFlagSet("prio", flag.ContinueOnError)
	taskSel := fs.String("task", "", "任务 id 或名称")
	paths := fs.String("paths", "", "逗号分隔的文件/目录路径")
	preempt := fs.Bool("preempt", false, "抢占式：中断当前文件立即开始")
	clear := fs.Bool("clear", false, "清空全部优先级")
	_ = fs.Parse(args)
	t, err := needTask(app, *taskSel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if *clear {
		return execCtl(app, t, taskctl.Request{Op: "unprio"})
	}
	ps := splitPaths(*paths)
	if len(ps) == 0 {
		fmt.Fprintln(os.Stderr, "需要 --paths a/b.zip,c/d 或 --clear")
		return 2
	}
	return execCtl(app, t, taskctl.Request{Op: "prioritize", Paths: ps, Preempt: *preempt})
}

func cmdSelect(app *App, args []string) int {
	fs := flag.NewFlagSet("select", flag.ContinueOnError)
	taskSel := fs.String("task", "", "任务 id 或名称")
	paths := fs.String("paths", "", "逗号分隔的文件/目录路径")
	on := fs.Bool("on", false, "勾选（默认为取消勾选）")
	_ = fs.Parse(args)
	t, err := needTask(app, *taskSel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	ps := splitPaths(*paths)
	if len(ps) == 0 {
		fmt.Fprintln(os.Stderr, "需要 --paths")
		return 2
	}
	code := 0
	for _, p := range ps {
		if c := execCtl(app, t, taskctl.Request{Op: "select", Path: p, On: on}); c != 0 {
			code = c
		}
	}
	return code
}

func cmdFilter(app *App, args []string) int {
	fs := flag.NewFlagSet("filter", flag.ContinueOnError)
	taskSel := fs.String("task", "", "任务 id 或名称")
	include := fs.String("include", "", "仅同步这些扩展名（逗号分隔，如 mp4,mkv）")
	exclude := fs.String("exclude", "", "不同步这些扩展名")
	clear := fs.Bool("clear", false, "清空筛选")
	_ = fs.Parse(args)
	t, err := needTask(app, *taskSel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if !*clear && *include == "" && *exclude == "" {
		fmt.Printf("当前筛选：仅同步 %v / 排除 %v（用 --include/--exclude/--clear 修改）\n",
			t.IncludeExt, t.ExcludeExt)
		return 0
	}
	return execCtl(app, t, taskctl.Request{
		Op: "filters", Include: splitPaths(*include), Exclude: splitPaths(*exclude)})
}

func cmdPauseResume(app *App, args []string, op string) int {
	fs := flag.NewFlagSet(op, flag.ContinueOnError)
	taskSel := fs.String("task", "", "任务 id 或名称")
	_ = fs.Parse(args)
	t, err := needTask(app, *taskSel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	return execCtl(app, t, taskctl.Request{Op: op})
}

func needTask(app *App, sel string) (store.Task, error) {
	if sel == "" {
		return store.Task{}, fmt.Errorf("需要 --task <id|名称>")
	}
	return pickTask(app, sel)
}
