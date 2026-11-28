//go:build !windows

// render.go —— 帧渲染（纯函数：Model + 尺寸 → 整屏文本，可单测）
// 颜色用基础 ANSI；CJK 宽度用 uniseg 对齐。
package tui

import (
	"fmt"
	"strings"

	"github.com/rivo/uniseg"

	"bdpanmanager/internal/engine"
)

const (
	cReset  = "\x1b[0m"
	cDim    = "\x1b[90m"
	cGreen  = "\x1b[32m"
	cCyan   = "\x1b[36m"
	cYellow = "\x1b[33m"
	cRed    = "\x1b[31m"
	cBold   = "\x1b[1m"
	cBar    = "\x1b[96m"
)

// Render 生成一帧（不含清屏指令）
func Render(m *Model, width, height int) string {
	var b strings.Builder
	if m.Help {
		renderHelp(&b, width, height)
		return b.String()
	}
	switch m.Screen {
	case ScreenTasks:
		renderTasks(m, &b, width, height)
	default:
		renderTree(m, &b, width, height)
	}
	return b.String()
}

func truncPad(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if uniseg.StringWidth(s) > w {
		var b strings.Builder
		g := uniseg.NewGraphemes(s)
		cur := 0
		for g.Next() {
			gl := g.Str()
			gw := uniseg.StringWidth(gl)
			if cur+gw > w-1 {
				break
			}
			b.WriteString(gl)
			cur += gw
		}
		s = b.String() + "…"
		if uniseg.StringWidth(s) > w {
			s = s[:w]
		}
		return s
	}
	return s + strings.Repeat(" ", w-uniseg.StringWidth(s))
}

func bar(pct float64, w int) string {
	if w < 3 {
		return ""
	}
	filled := int(pct*float64(w) + 0.5)
	if filled > w {
		filled = w
	}
	return cBar + strings.Repeat("█", filled) + cDim + strings.Repeat("░", w-filled) + cReset
}

func renderHeader(m *Model, b *strings.Builder, w int) {
	title := " bdpan-sync · 终端管理 "
	if m.Screen == ScreenTree {
		running := ""
		for _, t := range m.Tasks {
			if t.ID == m.TreeData.TaskID && t.Running {
				running = cCyan + " ● 运行中" + cReset
			}
		}
		title = " 📁 " + m.TreeData.TaskName + " " + running
	}
	b.WriteString(cBold + cCyan + truncPad(title, w) + cReset + "\n")
}

func renderTasks(m *Model, b *strings.Builder, w, h int) {
	renderHeader(m, b, w)
	b.WriteString(cDim + truncPad(" ↑↓选择 Enter 文件列表 s 立即同步 x 停止 r 刷新源 ? 帮助 q 退出", w) + cReset + "\n")
	if len(m.Tasks) == 0 {
		b.WriteString("\n  (无任务；用 GUI 或 import-legacy 添加)\n")
		return
	}
	for i, t := range m.Tasks {
		cursor := "  "
		line := ""
		if i == m.TaskCursor {
			cursor = cCyan + "▶ " + cReset
		}
		led := cDim + "○" + cReset
		state := cDim + "停用" + cReset
		if t.Running {
			led = cCyan + "●" + cReset
			state = cCyan + t.Phase + cReset
		} else if t.Phase == "error" {
			led = cRed + "●" + cReset
			state = cRed + "失败" + cReset
		} else if t.Enabled {
			led = cGreen + "●" + cReset
			state = cGreen + "已启用" + cReset
		}
		pct := 0.0
		if t.Stats.BytesTotal > 0 {
			pct = float64(t.Stats.BytesDone) / float64(t.Stats.BytesTotal)
		}
		q := ""
		if t.HasQueue {
			q = fmt.Sprintf(" %s %3.0f%% %d/%d", bar(pct, 12), pct*100, t.Stats.Done, t.Stats.Total)
			if t.Stats.Pending > 0 {
				q += cYellow + fmt.Sprintf(" ·%d待同步", t.Stats.Pending) + cReset
			}
			if t.Stats.Failed > 0 {
				q += cRed + fmt.Sprintf(" ✗%d", t.Stats.Failed) + cReset
			}
		}
		line = fmt.Sprintf("%s%s %s %s%s", cursor, led, truncPad(t.Name, 22), state, q)
		b.WriteString(truncPadANSI(line, w) + "\n")
		if i == m.TaskCursor && t.PhaseMsg != "" {
			b.WriteString(cDim + "    " + truncPad(t.PhaseMsg, min(w-4, 80)) + cReset + "\n")
		}
	}
}

// truncPadANSI 按可见宽度截断/补齐（忽略 ANSI 转义序列的宽度）
func truncPadANSI(s string, w int) string {
	// 计算可见宽度
	clean := stripANSI(s)
	vw := uniseg.StringWidth(clean)
	if vw >= w {
		return s // 少见超宽：原样输出，终端自动换行可接受
	}
	return s + strings.Repeat(" ", w-vw)
}

func stripANSI(s string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !((s[j] >= 'a' && s[j] <= 'z') || (s[j] >= 'A' && s[j] <= 'Z')) {
				j++
			}
			i = j + 1
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// clipRunes 按字符数截断（按字节切会切坏中文/emoji）
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func fileStatusText(f *engine.FileEntry) (string, string) {
	switch f.Status {
	case engine.StatusDone:
		return "✓ 完成", cGreen
	case engine.StatusActive:
		pct := int(f.Progress * 100)
		if f.Speed != "" {
			return fmt.Sprintf("⇣ %d%% %s", pct, f.Speed), cCyan
		}
		return fmt.Sprintf("⇣ %d%%", pct), cCyan
	case engine.StatusFailed:
		return "✗ " + clipRunes(f.Error, 24), cRed
	case engine.StatusFiltered:
		return "⊘ 已过滤", cDim
	case engine.StatusRemoved:
		return "⊘ 源已删", cDim
	default:
		return "· 等待", cDim
	}
}

func renderTree(m *Model, b *strings.Builder, w, h int) {
	renderHeader(m, b, w)
	if m.TreeData.Empty {
		b.WriteString("\n  尚无文件清单：按 r 刷新同步源，或 s 立即同步一次\n")
		renderFooter(m, b, w)
		return
	}
	st := m.TreeData.Stats
	pct := 0.0
	if st.BytesTotal > 0 {
		pct = float64(st.BytesDone) / float64(st.BytesTotal)
	}
	inc := strings.Join(m.TreeData.IncludeExt, ",")
	if inc == "" {
		inc = "全部"
	}
	exc := strings.Join(m.TreeData.ExcludeExt, ",")
	if exc == "" {
		exc = "无"
	}
	head2 := fmt.Sprintf(" %s %3.0f%%  ✓%d ⇣%d ·%d ✗%d ⊘%d | 仅:%s 排:%s",
		bar(pct, 20), pct*100, st.Done, st.Active, st.Pending, st.Failed, st.Filtered, inc, exc)
	b.WriteString(truncPadANSI(head2, w) + "\n")

	// 视口滚动
	bodyH := h - 4 // 头 2 行 + 底 2 行
	if bodyH < 3 {
		bodyH = 3
	}
	start := 0
	if m.Cursor >= bodyH {
		start = m.Cursor - bodyH + 1
	}
	end := start + bodyH
	if end > len(m.Rows) {
		end = len(m.Rows)
	}
	for i := start; i < end; i++ {
		r := m.Rows[i]
		cursor := "  "
		if i == m.Cursor {
			cursor = cCyan + "▶ " + cReset
		}
		indent := strings.Repeat("  ", r.Depth)
		var line string
		if r.Node.IsDir {
			box := "☑"
			if !r.Node.Selected {
				if r.Node.HasUnselected && r.Node.Stats.Total > 0 &&
					r.Node.Stats.Unselected < r.Node.Stats.Total {
					box = "◐"
				} else {
					box = "☐"
				}
			}
			dpct := 0.0
			if r.Node.Stats.BytesTotal > 0 {
				dpct = float64(r.Node.Stats.BytesDone) / float64(r.Node.Stats.BytesTotal)
			}
			name := r.Node.Name + "/"
			line = fmt.Sprintf("%s%s%s %s %s [%d/%d %3.0f%%%s]", cursor, indent, box,
				truncPad(name, 30), bar(dpct, 10), r.Node.Stats.Done, r.Node.Stats.Total, dpct*100,
				dirHint(r.Node))
		} else {
			f := r.Node.File
			box := "☑"
			if !r.Node.Selected {
				box = "☐"
			}
			mark := " "
			if m.Marked[r.Node.Path] {
				mark = cYellow + "◈" + cReset
			}
			txt, color := fileStatusText(f)
			star := " "
			if f.Prio > 0 {
				star = "⭐"
			}
			line = fmt.Sprintf("%s%s%s%s%s %s %s %s %s%s", cursor, indent, box, mark,
				truncPad(r.Node.Name, 30), truncPad(f.SizeH, 9), color+txt+cReset, star,
				progressSuffix(f, color), "")
		}
		b.WriteString(truncPadANSI(line, w) + "\n")
	}
	renderFooter(m, b, w)
}

func dirHint(n *engine.TreeNode) string {
	var parts []string
	if n.Stats.Active > 0 {
		parts = append(parts, fmt.Sprintf("⇣%d", n.Stats.Active))
	}
	if n.Stats.Failed > 0 {
		parts = append(parts, fmt.Sprintf("✗%d", n.Stats.Failed))
	}
	if n.Stats.Unselected > 0 {
		parts = append(parts, fmt.Sprintf("☐%d", n.Stats.Unselected))
	}
	if len(parts) == 0 {
		return ""
	}
	return cYellow + " " + strings.Join(parts, " ") + cReset
}

func progressSuffix(f *engine.FileEntry, color string) string {
	if f.Status == engine.StatusActive && f.Progress > 0 {
		return " " + color + fmt.Sprintf("%.0f%%", f.Progress*100) + cReset
	}
	return ""
}

func renderFooter(m *Model, b *strings.Builder, w int) {
	b.WriteString(cDim + strings.Repeat("─", min(w, 60)) + cReset + "\n")
	if m.EditStep > 0 {
		label := "仅同步扩展名"
		if m.EditStep == 2 {
			label = "排除扩展名"
		}
		b.WriteString(cYellow + " " + label + ": " + cReset + m.EditBuf + "▏" + cDim + "  (回车确认 esc 取消)" + cReset + "\n")
		return
	}
	hint := " Space标记 x勾选 p优先 P插队 f筛选 r刷新源 t队列视图 R重试 s同步 z暂停 q返回 ?帮助"
	if m.Msg != "" {
		b.WriteString(cGreen + truncPad(" ✓ "+m.Msg, w) + cReset + "\n")
	}
	b.WriteString(cDim + truncPad(hint, w) + cReset + "\n")
}

func renderHelp(b *strings.Builder, w, h int) {
	lines := []string{
		cBold + " bdpan-sync TUI 帮助" + cReset,
		"",
		cCyan + " 任务列表屏" + cReset,
		"  ↑↓/jk 选择   Enter/t 打开文件树   s 立即同步   x 停止",
		"  r 刷新同步源（新文件入队）   ? 帮助   q 退出",
		"",
		cCyan + " 文件树屏" + cReset,
		"  ↑↓/jk 移动   ←→/hl 折叠展开   Space 标记（批量）   a 标记全部   A 清空标记",
		"  x 勾选/取消勾选（目录作用于子树，决定是否下载）",
		"  p 优先同步标记文件   P 抢占式插队（中断当前文件立即开始）   u 清空优先级",
		"  f 类型筛选（仅同步/排除扩展名）   R 重试失败文件",
		"  r 刷新同步源   t 树/队列视图切换   s 立即同步   z 暂停   Z 恢复",
		"  g/G 首/末行   q 返回任务列表",
		"",
		cDim + " 按任意键返回" + cReset,
	}
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
