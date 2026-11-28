// queue.go —— 队列持久化、清单合并（覆盖策略求值）与树构建
package engine

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// QueuePath 队列文件路径
func QueuePath(stateDir, taskID string) string {
	return filepath.Join(stateDir, "task-"+taskID+".queue.json")
}

// LoadQueue 读取队列；不存在返回空队列（不报错）
func LoadQueue(stateDir, taskID string) (*Queue, error) {
	b, err := os.ReadFile(QueuePath(stateDir, taskID))
	if err != nil {
		if os.IsNotExist(err) {
			return &Queue{TaskID: taskID}, nil
		}
		return nil, err
	}
	var q Queue
	if err := json.Unmarshal(b, &q); err != nil {
		return &Queue{TaskID: taskID}, nil // 损坏则重建
	}
	for _, f := range q.Files {
		if f.PathB64 != "" {
			if raw, err := base64.StdEncoding.DecodeString(f.PathB64); err == nil {
				f.Path = string(raw)
			}
			f.PathB64 = ""
		}
	}
	if q.TaskID == "" {
		q.TaskID = taskID
	}
	return &q, nil
}

// Save 原子写盘。文件名含历史遗留的非 UTF-8 字节时，JSON 会把无效字节替换成
// U+FFFD 导致下载时对不上远端路径 —— 这类路径用 base64 旁路（PathB64），加载
// 时还原成原始字节。
func (q *Queue) Save(stateDir string) error {
	q.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	for _, f := range q.Files {
		if f.Path != "" && !utf8.ValidString(f.Path) {
			f.PathB64 = base64.StdEncoding.EncodeToString([]byte(f.Path))
		} else {
			f.PathB64 = ""
		}
	}
	b, err := json.MarshalIndent(q, "", "  ")
	if err != nil {
		return err
	}
	p := QueuePath(stateDir, q.TaskID)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// localFileState 本地文件的求值所需信息
type localFileState struct {
	Exists     bool
	Incomplete bool // 断点文件仍在：目标文件是半成品
	Size       int64
	Mtime      int64
	MD5        string // 仅 md5 策略需要时计算
}

// ShouldDownload 覆盖策略求值：本地不满足“已是最新”时需要下载。
// 语义与 v1.0 bash 完全一致（md5 缺失时退回大小对比；size 带 ±0.5%+ 容差），
// 但半成品文件（.BaiduPCS-Go-downloading 仍在）一律重下续传——否则中断后留下的
// 截断文件会被 skip 策略当成"本地已有"永久跳过。
func ShouldDownload(mode string, e *FileEntry, lc localFileState) bool {
	if !lc.Exists || lc.Incomplete {
		return true
	}
	switch mode {
	case "overwrite":
		return true
	case "skip":
		return false
	case "md5":
		if e.MD5 != "" {
			return lc.MD5 != e.MD5 // 本地 md5 读不出（空）视为不一致，同 v1.0 md5sum 失败语义
		}
		return lc.Size != e.Size
	case "size":
		d := e.Size - lc.Size
		if d < 0 {
			d = -d
		}
		tol := int64(1024)
		if lc.Size > 1 {
			tol = int64(float64(lc.Size) * 0.006)
		}
		return d > tol
	case "mtime":
		return ParseMtimeEpoch(e.Mtime) > lc.Mtime
	}
	return false
}

// LocalProbe 探测本地文件状态（md5 仅在需要时计算）
type LocalProbe func(localPath string, needMD5 bool) localFileState

// DefaultLocalProbe 真实文件系统探测
func DefaultLocalProbe(localPath string, needMD5 bool) localFileState {
	st := localFileState{}
	fi, err := os.Stat(localPath)
	if err != nil || fi.IsDir() {
		return st
	}
	st.Exists = true
	st.Size = fi.Size()
	st.Mtime = fi.ModTime().Unix()
	if _, err := os.Stat(localPath + DownloadingSuffix); err == nil {
		st.Incomplete = true
	}
	if needMD5 {
		if f, err := os.Open(localPath); err == nil {
			h := md5.New()
			_, _ = io.Copy(h, f)
			f.Close()
			st.MD5 = hex.EncodeToString(h.Sum(nil))
		}
	}
	return st
}

// MergeOptions 一轮清单合并参数
type MergeOptions struct {
	Staging string     // 本轮 staging（新/待下载条目指向它）
	Prefs   Prefs      // 策略与筛选
	Local   string     // 本地根目录
	Probe   LocalProbe // 默认 DefaultLocalProbe
	Now     string     // 完成时间戳
}

// MergeManifest 把一轮远端清单并入队列：
//   - 清单中不再存在的条目 → removed
//   - 新文件 → pending（或 filtered）
//   - 既有条目：远端内容变化且本地按策略需要 → 回 pending；本地已满足 → done
//   - staging 更新到最新一轮（仅对非终态或需重下的条目）
//
// 返回（新增数, 变更数）。
func (q *Queue) MergeManifest(mf []ManifestEntry, opt MergeOptions) (added, changed int) {
	if opt.Probe == nil {
		opt.Probe = DefaultLocalProbe
	}
	if opt.Now == "" {
		opt.Now = time.Now().Format("2006-01-02 15:04:05")
	}
	q.Round++
	if !containsStr(q.Stagings, opt.Staging) {
		q.Stagings = append(q.Stagings, opt.Staging)
	}
	inManifest := map[string]bool{}
	for _, m := range mf {
		if !SafeRelPath(m.Path) {
			continue // 异常路径不入队，也不据此删除任何东西
		}
		inManifest[m.Path] = true
		pass := PassFilter(opt.Prefs.IncludeExt, opt.Prefs.ExcludeExt, m.Path)
		old := q.Entry(m.Path)
		if old == nil {
			e := &FileEntry{
				Path: m.Path, SizeH: m.SizeH, Size: m.Size, Mtime: m.Mtime, MD5: m.MD5,
				Staging: opt.Staging, Status: StatusPending, Seq: q.NextSeq,
			}
			q.NextSeq++
			q.Files = append(q.Files, e)
			added++
			old = e
		} else {
			old.SizeH, old.Size, old.Mtime, old.MD5 = m.SizeH, m.Size, m.Mtime, m.MD5
		}
		// 求值本地状态（removed/filtered 不探测，省 IO）
		if old.Status == StatusRemoved {
			old.Status = StatusPending
			old.Staging = opt.Staging
			old.Progress, old.Error = 0, ""
			changed++
		}
		if !pass {
			if old.Status != StatusFiltered {
				old.PrevStatus = old.Status
				old.Status = StatusFiltered
				changed++
			}
			continue
		}
		if old.Status == StatusFiltered && pass {
			switch old.PrevStatus {
			case StatusDone:
				old.Status = StatusDone
				old.Progress, old.DoneAt = 1, opt.Now
			case StatusFailed:
				old.Status = StatusFailed
			default:
				old.Status = StatusPending
			}
			old.PrevStatus = ""
			changed++
		}
		if old.Status == StatusActive { // 引擎重启恢复路径不会走到这里；保险处理
			old.Status = StatusPending
		}
		if old.Status == StatusDone || old.Status == StatusFailed || old.Status == StatusPending {
			needMD5 := opt.Prefs.OverwriteMode == "md5" && old.MD5 != ""
			localPath := filepath.Join(opt.Local, old.Path)
			lc := opt.Probe(localPath, false)
			if needMD5 && lc.Exists {
				if old.LocalMD5 != "" && old.LocalMD5Size == lc.Size && old.LocalMD5Mtime == lc.Mtime {
					lc.MD5 = old.LocalMD5 // size+mtime 未变，复用上次哈希（避免每轮全库重哈希）
				} else {
					lc = opt.Probe(localPath, true)
					if lc.MD5 != "" {
						old.LocalMD5, old.LocalMD5Size, old.LocalMD5Mtime = lc.MD5, lc.Size, lc.Mtime
					}
				}
			}
			if ShouldDownload(opt.Prefs.OverwriteMode, old, lc) {
				if old.Status != StatusPending {
					changed++
				}
				old.Status = StatusPending
				old.Progress, old.Error, old.DoneAt = 0, "", ""
				old.Staging = opt.Staging
			} else {
				if old.Status != StatusDone {
					old.Progress, old.DoneAt = 1, opt.Now
					changed++
				}
				old.Status = StatusDone
				old.Speed = ""
			}
		}
	}
	// 清单中消失的条目
	for _, f := range q.Files {
		if !inManifest[f.Path] && f.Status != StatusRemoved {
			f.Status = StatusRemoved
			f.Progress, f.Speed = 0, ""
			changed++
		}
	}
	return added, changed
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ReapplyFilters 筛选条件变化后重估全部条目状态。被过滤时记住原状态
// （PrevStatus），取消过滤后恢复（done/failed 不会误变回 pending）。
func (q *Queue) ReapplyFilters(prefs Prefs) (changed int) {
	for _, f := range q.Files {
		pass := PassFilter(prefs.IncludeExt, prefs.ExcludeExt, f.Path)
		if !pass && f.Status != StatusFiltered && f.Status != StatusRemoved {
			f.PrevStatus = f.Status
			f.Status = StatusFiltered
			f.Progress, f.Speed, f.Error = 0, "", ""
			changed++
		} else if pass && f.Status == StatusFiltered {
			switch f.PrevStatus {
			case StatusDone, StatusFailed:
				f.Status = f.PrevStatus
				if f.Status == StatusDone {
					f.Progress = 1
				}
			default:
				f.Status = StatusPending
			}
			f.PrevStatus = ""
			changed++
		}
	}
	return changed
}

// RecoverActive 把 active 条目回落为 pending（引擎启动时调用，断点由 BaiduPCS-Go
// 的 .BaiduPCS-Go-downloading 续传标记接管）
func (q *Queue) RecoverActive() int {
	n := 0
	for _, f := range q.Files {
		if f.Status == StatusActive {
			f.Status = StatusPending
			f.Speed = ""
			n++
		}
	}
	return n
}

// UnusedStagings 返回不再被 pending/active/failed 条目引用的 staging 目录
// （failed 也保留引用：重试失败文件时 staging 必须还在）
func (q *Queue) UnusedStagings() []string {
	used := map[string]bool{}
	for _, f := range q.Files {
		if (f.Status == StatusPending || f.Status == StatusActive || f.Status == StatusFailed) && f.Staging != "" {
			used[f.Staging] = true
		}
	}
	var out []string
	for _, s := range q.Stagings {
		if !used[s] {
			out = append(out, s)
		}
	}
	return out
}

// ForgetStaging 从记录中移除一个 staging
func (q *Queue) ForgetStaging(dir string) {
	var out []string
	for _, s := range q.Stagings {
		if s != dir {
			out = append(out, s)
		}
	}
	q.Stagings = out
}

// ---------- 树构建（GUI/TUI 共用） ----------

// TreeNode 树节点（目录或文件叶子），带聚合统计
type TreeNode struct {
	Name     string      `json:"name"`
	Path     string      `json:"path"` // 相对路径；根为 ""
	IsDir    bool        `json:"is_dir"`
	File     *FileEntry  `json:"file,omitempty"` // 文件叶子
	Children []*TreeNode `json:"children,omitempty"`
	Stats    Stats       `json:"stats"`
	// Partial: 目录下有未勾选后代；Root 层用 HasUnselected 判断
	HasUnselected bool `json:"has_unselected"`
	Selected      bool `json:"selected"` // 目录: 全部后代已勾选
}

// BuildTree 由扁平条目构建树；目录排前、按名称排序；聚合统计自底向上。
func BuildTree(files []*FileEntry, prefs Prefs) *TreeNode {
	root := &TreeNode{Name: "", Path: "", IsDir: true}
	nodes := map[string]*TreeNode{"": root}
	var nodeFor func(dir string) *TreeNode
	nodeFor = func(dir string) *TreeNode {
		if n, ok := nodes[dir]; ok {
			return n
		}
		parent := nodeFor(parentDir(dir))
		n := &TreeNode{Name: baseName(dir), Path: dir, IsDir: true}
		parent.Children = append(parent.Children, n)
		nodes[dir] = n
		return n
	}
	for _, f := range files {
		dir := parentDir(f.Path)
		parent := nodeFor(dir)
		parent.Children = append(parent.Children, &TreeNode{
			Name: baseName(f.Path), Path: f.Path, IsDir: false, File: f,
		})
	}
	var agg func(n *TreeNode)
	agg = func(n *TreeNode) {
		if !n.IsDir {
			sel := SelectedFor(prefs.Deselected, prefs.Reselected, n.Path)
			n.Selected = sel
			n.Stats.Add(n.File, sel)
			n.HasUnselected = !sel
			return
		}
		sort.SliceStable(n.Children, func(i, j int) bool {
			a, b := n.Children[i], n.Children[j]
			if a.IsDir != b.IsDir {
				return a.IsDir
			}
			return a.Name < b.Name
		})
		allSel := len(n.Children) > 0
		for _, c := range n.Children {
			agg(c)
			n.Stats.Total += c.Stats.Total
			n.Stats.Done += c.Stats.Done
			n.Stats.Pending += c.Stats.Pending
			n.Stats.Active += c.Stats.Active
			n.Stats.Failed += c.Stats.Failed
			n.Stats.Filtered += c.Stats.Filtered
			n.Stats.Removed += c.Stats.Removed
			n.Stats.Unselected += c.Stats.Unselected
			n.Stats.BytesTotal += c.Stats.BytesTotal
			n.Stats.BytesDone += c.Stats.BytesDone
			if c.HasUnselected {
				allSel = false
			}
		}
		// 根目录自身也可能被整体取消勾选
		if n.Path != "" && !SelectedFor(prefs.Deselected, prefs.Reselected, n.Path) {
			allSel = false
		}
		n.Selected = allSel
		n.HasUnselected = n.Path != "" && (!SelectedFor(prefs.Deselected, prefs.Reselected, n.Path)) || !allSel
	}
	agg(root)
	return root
}

func parentDir(p string) string {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return ""
	}
	return p[:i]
}

func baseName(p string) string {
	i := strings.LastIndex(p, "/")
	if i < 0 {
		return p
	}
	return p[i+1:]
}
