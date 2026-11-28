// Package engine Go 原生同步引擎：把一次同步建模为可观测、可控制的文件队列。
// 与 GUI / headless 共用；取代 v1.0 生成的 bash 脚本。
package engine

import (
	"path/filepath"
	"sort"
	"strings"
)

// 文件条目状态
const (
	StatusPending  = "pending"  // 等待同步（0%）
	StatusActive   = "active"   // 正在同步
	StatusDone     = "done"     // 已完成（含本地已存在按策略跳过）
	StatusFailed   = "failed"   // 上次尝试失败
	StatusFiltered = "filtered" // 被类型筛选排除
	StatusRemoved  = "removed"  // 分享源中已消失（镜像模式本地会被清理）
)

// FileEntry 队列中的一个文件（相对任务根目录的路径为唯一键）
type FileEntry struct {
	Path       string  `json:"path"`               // "Odoo/deb/x.deb"；可能含历史遗留非 UTF-8 字节
	PathB64    string  `json:"path_b64,omitempty"` // Save 时对非 UTF-8 路径自动填充，加载还原
	Size       int64   `json:"size"`               // 字节数（由人性化大小换算，近似）
	SizeH      string  `json:"size_h"`
	Mtime      string  `json:"mtime,omitempty"` // 网盘修改时间 "2026-09-30 01:05:32"
	MD5        string  `json:"md5,omitempty"`
	Staging    string  `json:"staging"` // 网盘侧 staging run 目录（绝对路径前缀）
	Status     string  `json:"status"`
	Progress   float64 `json:"progress"` // 0~1
	Speed      string  `json:"speed,omitempty"`
	Prio       int     `json:"prio,omitempty"` // 越大越先同步
	Seq        int64   `json:"seq"`            // 入队顺序，先见先得
	Error      string  `json:"error,omitempty"`
	DoneAt     string  `json:"done_at,omitempty"`
	PrevStatus string  `json:"prev_status,omitempty"` // 被类型筛选排除前的状态（取消筛选后恢复）
	// 本地 MD5 缓存（md5 策略用）：size+mtime 没变就复用，避免每次刷新全库重哈希
	LocalMD5        string `json:"local_md5,omitempty"`
	LocalMD5Size    int64  `json:"local_md5_size,omitempty"`
	LocalMD5Mtime   int64  `json:"local_md5_mtime,omitempty"`
}

// Queue 一个任务的完整文件队列（持久化在 state 目录 task-<id>.queue.json）
type Queue struct {
	TaskID    string       `json:"task_id"`
	UpdatedAt string       `json:"updated_at"`
	Round     int          `json:"round"` // 第几轮清单刷新
	NextSeq   int64        `json:"next_seq"`
	Stagings  []string     `json:"stagings"` // 本队列生命周期内用过的 staging（清理用）
	Files     []*FileEntry `json:"files"`
	// 上一轮清单条目数（manifestShrank 与它比较；用队列总条数会把历史 removed
	// 算进去，上游修剪一次后镜像删除就被永久误禁）
	PrevManifest int `json:"prev_manifest,omitempty"`
}

func (q *Queue) Entry(path string) *FileEntry {
	for _, f := range q.Files {
		if f.Path == path {
			return f
		}
	}
	return nil
}

// Stats 队列/子树的聚合统计
type Stats struct {
	Total      int   `json:"total"`
	Done       int   `json:"done"`
	Pending    int   `json:"pending"`
	Active     int   `json:"active"`
	Failed     int   `json:"failed"`
	Filtered   int   `json:"filtered"`
	Removed    int   `json:"removed"`
	Unselected int   `json:"unselected"` // 待同步且未勾选的数量
	BytesTotal int64 `json:"bytes_total"`
	BytesDone  int64 `json:"bytes_done"`
}

// AddBytesTo 按状态把条目大小累加进统计
func (s *Stats) Add(f *FileEntry, selected bool) {
	s.Total++
	if f.Status == StatusDone {
		s.BytesDone += f.Size
	}
	if f.Status != StatusRemoved && f.Status != StatusFiltered {
		s.BytesTotal += f.Size
	}
	switch f.Status {
	case StatusDone:
		s.Done++
	case StatusPending:
		s.Pending++
		if !selected {
			s.Unselected++
		}
	case StatusActive:
		s.Active++
	case StatusFailed:
		s.Failed++
	case StatusFiltered:
		s.Filtered++
	case StatusRemoved:
		s.Removed++
	}
}

// ---------- 类型筛选 ----------

// NormExtList 归一化扩展名列表：小写、去点、去空白、去重、保序
func NormExtList(exts []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range exts {
		e = strings.ToLower(strings.TrimSpace(e))
		e = strings.TrimPrefix(e, ".")
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, e)
	}
	return out
}

// ExtOf 取文件扩展名（小写、无点；无扩展名返回 ""）
func ExtOf(path string) string {
	name := filepath.Base(path)
	// 隐藏文件如 ".bashrc" 不算有扩展名
	if strings.HasPrefix(name, ".") && !strings.Contains(name[1:], ".") {
		return ""
	}
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	return strings.ToLower(ext)
}

// PassFilter 类型筛选：include 非空则仅同步其中的扩展名；exclude 优先排除。
// 无扩展名的文件扩展名视为 ""（可与列表中的空项匹配）。
func PassFilter(include, exclude []string, path string) bool {
	ext := ExtOf(path)
	if len(include) > 0 && !contains(include, ext) {
		return false
	}
	if contains(exclude, ext) {
		return false
	}
	return true
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ---------- 勾选（下载软件式树勾选） ----------
//
// 模型：Deselected = 未勾选前缀（目录或文件），Reselected = 其下重新勾选的例外。
// 一个路径的选取状态 = 匹配它的最长（最具体）前缀属于哪个列表；无匹配 = 已勾选。

// Covers a 是否为 path 的祖先或自身（按路径段，不是字符串前缀）
func Covers(a, path string) bool {
	if a == "" {
		return true
	}
	if a == path {
		return true
	}
	return strings.HasPrefix(path, a+"/")
}

// SafeRelPath 远端清单路径落进本地文件系统前的门禁：拒绝绝对路径、空段、
// "."、".." —— 否则 downloadOne/mirrorCleanup 的 filepath.Join 会被恶意或异常
// 文件名带出 LocalDir。
func SafeRelPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// SelectedFor 求路径勾选状态
func SelectedFor(deselected, reselected []string, path string) bool {
	best, bestIn := "", false // 最具体的前缀匹配
	for _, d := range deselected {
		if Covers(d, path) && len(d) > len(best) {
			best, bestIn = d, true
		}
	}
	for _, r := range reselected {
		if Covers(r, path) && len(r) > len(best) {
			best, bestIn = r, false
		}
	}
	return !bestIn
}

// ToggleSelection 勾选/取消勾选一个路径（目录会作用于整棵子树），返回新列表。
// off: 加入 Deselected 并清掉其下所有更细的标记；on: 加入 Reselected（若未整体被
// 取消则什么都不加）。
func ToggleSelection(deselected, reselected []string, path string, on bool) (nd, nr []string) {
	path = strings.Trim(path, "/")
	if path == "" {
		return NormalizeSel(deselected, reselected) // 根目录整体切换由调用方展开
	}
	if on {
		nr = pruneUnder(reselected, path)
		if !SelectedFor(deselected, reselected, path) {
			nr = append(nr, path) // 被上级前缀取消 → 加例外
		}
		nd = pruneUnder(deselected, path) // 不动覆盖 path 的上级前缀
		// 例外若与未勾选前缀完全相同则无意义
		if contains(nd, path) {
			nr = removeOne(nr, path)
		}
	} else {
		nd = append(pruneUnder(deselected, path), path)
		nr = pruneUnder(reselected, path)
	}
	return NormalizeSel(nd, nr)
}

// pruneUnder 移除列表中被 p 覆盖（p 是其祖先或自身）的条目
func pruneUnder(list []string, p string) []string {
	var out []string
	for _, x := range list {
		if !Covers(p, x) {
			out = append(out, x)
		}
	}
	return out
}

func removeOne(list []string, v string) []string {
	var out []string
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

// NormalizeSel 排序去重，并去掉被同列表更短前缀覆盖的冗余项
func NormalizeSel(deselected, reselected []string) (nd, nr []string) {
	dedupe := func(in []string) []string {
		seen := map[string]bool{}
		var out []string
		for _, x := range in {
			x = strings.Trim(x, "/")
			if x != "" && !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}
		sort.Strings(out)
		return out
	}
	nd = dedupe(deselected)
	nr = dedupe(reselected)
	// 去掉完全相同条目（勾选优先级按“更具体”判断，相同长度时 Reselected 生效，
	// 但相同条目同时出现是脏数据）
	for _, r := range nr {
		nd = removeOne(nd, r)
	}
	// 冗余：同列表中被更短前缀覆盖的
	nd = pruneRedundant(nd)
	nr = pruneRedundant(nr)
	// Reselected 中没有任何 Deselected 覆盖的条目无意义（本来就选中）
	var kept []string
	for _, r := range nr {
		for _, d := range nd {
			if Covers(d, r) {
				kept = append(kept, r)
				break
			}
		}
	}
	return nd, kept
}

func pruneRedundant(list []string) []string {
	var out []string
	for _, x := range list {
		redundant := false
		for _, y := range list {
			if y != x && Covers(y, x) {
				redundant = true
				break
			}
		}
		if !redundant {
			out = append(out, x)
		}
	}
	return out
}

// ---------- 优先级 ----------

// Boost 把 paths 提到当前最高优先级之上（同批同级，按 Seq 排）
func (q *Queue) Boost(paths []string) int {
	max := 0
	for _, f := range q.Files {
		if f.Prio > max {
			max = f.Prio
		}
	}
	set := map[string]bool{}
	for _, p := range paths {
		set[strings.Trim(p, "/")] = true
	}
	n := 0
	for _, f := range q.Files {
		if set[f.Path] {
			f.Prio = max + 1
			n++
		}
	}
	return n
}

// ClearPrio 清除优先级标记：paths 为空清空全部，否则只清指定路径
// （"取消选中的优先同步"只作用于点选的文件，不能动其他排队中的文件）
func (q *Queue) ClearPrio(paths []string) int {
	set := map[string]bool{}
	for _, p := range paths {
		set[strings.Trim(p, "/")] = true
	}
	n := 0
	for _, f := range q.Files {
		if f.Prio != 0 && (len(set) == 0 || set[f.Path]) {
			f.Prio = 0
			n++
		}
	}
	return n
}

// Pickable 队列是否还有可下载条目（勾选 × 筛选 × pending）
func (q *Queue) Pickable(prefs Prefs) *FileEntry {
	var best *FileEntry
	for _, f := range q.Files {
		if f.Status != StatusPending {
			continue
		}
		if !PassFilter(prefs.IncludeExt, prefs.ExcludeExt, f.Path) {
			continue
		}
		if !SelectedFor(prefs.Deselected, prefs.Reselected, f.Path) {
			continue
		}
		if best == nil || f.Prio > best.Prio || (f.Prio == best.Prio && f.Seq < best.Seq) {
			best = f
		}
	}
	return best
}

// HasWork 除 filtered/removed 外是否有 pending（含未勾选的，用于区分“没得下”与“都没勾”）
func (q *Queue) HasWork() bool {
	for _, f := range q.Files {
		if f.Status == StatusPending {
			return true
		}
	}
	return false
}

// Prefs 引擎工作所需的任务偏好（store.Task 的投影，便于测试）
type Prefs struct {
	OverwriteMode string // skip|md5|size|mtime|overwrite
	DeleteLocal   bool
	IncludeExt    []string
	ExcludeExt    []string
	Deselected    []string
	Reselected    []string
}
