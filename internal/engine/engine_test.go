package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// realHeader 本机 BaiduPCS-Go v4.0.2 ls -l 的真实表头
const realHeader = "  #        FS ID          APP ID     文件大小       创建日期             修改日期                MD5(可能不正确时,为空)                                                             文件(目录)  "

// realLSLMix 构造一份字段齐全的 ls -l 输出（解析按 token 进行，列对齐无关紧要，
// 但保留与真实输出一致的空格密度）。
func realLSLMix(rows ...RawRow) string {
	var b strings.Builder
	b.WriteString("\n当前目录: /x\n----\n" + realHeader + "\n")
	for i, r := range rows {
		if r.Kind == "D" {
			fmt.Fprintf(&b, "  %d   %d            %d  -         %s  %s                                    %s/\n",
				i, 100000+i, 0, "2016-06-12 08:04:56", "2023-04-26 21:47:48", r.Name)
			continue
		}
		mtime := r.Mtime
		if mtime == "" {
			mtime = "2026-09-21 14:07:24"
		}
		fmt.Fprintf(&b, "  %d   %d            %d  %-8s  %s  %s  %-32s  %s\n",
			i, 200000+i, 0, r.Size, "2026-09-21 14:07:24", mtime, r.MD5, r.Name)
	}
	b.WriteString("                     总: 0B                                                      文件总数: 0, 目录总数: 0  \n----\n")
	return b.String()
}

func TestParseLSLRealMix(t *testing.T) {
	out := realLSLMix(
		RawRow{Kind: "D", Name: "SampleFolder"},
		RawRow{Kind: "D", Name: "示例目录"},
		RawRow{Kind: "F", Name: "odoo_19.0+e.20260920_all.deb", Size: "275.53MB",
			Mtime: "2026-09-21 14:07:24", MD5: "0123456789abcdef0123456789abcdef"},
		RawRow{Kind: "F", Name: "带空格 的文件名.txt", Size: "8.12KB",
			Mtime: "2026-09-22 14:05:31", MD5: "abcdef0123456789abcdef0123456789"},
	)
	rows := ParseLSL(out)
	if len(rows) != 4 {
		t.Fatalf("行数 got=%d want=4: %+v", len(rows), rows)
	}
	if rows[0].Kind != "D" || rows[0].Name != "SampleFolder" {
		t.Fatalf("row0: %+v", rows[0])
	}
	if rows[1].Name != "示例目录" {
		t.Fatalf("中文目录名: %+v", rows[1])
	}
	f := rows[2]
	if f.Name != "odoo_19.0+e.20260920_all.deb" || f.Size != "275.53MB" ||
		f.MD5 != "0123456789abcdef0123456789abcdef" || f.Mtime != "2026-09-21 14:07:24" {
		t.Fatalf("文件行元数据错: %+v", f)
	}
	if rows[3].Name != "带空格 的文件名.txt" || rows[3].Size != "8.12KB" {
		t.Fatalf("带空格文件名解析错: %+v", rows[3])
	}
}

func TestParseLSLNoHeader(t *testing.T) {
	if rows := ParseLSL("错误输出\n没有表头\n"); len(rows) != 0 {
		t.Fatalf("无表头应返回空, got %+v", rows)
	}
}

// Synthetic listing with spaces, Unicode names and checksums.
func TestParseLSLRealWorld(t *testing.T) {
	b, err := os.ReadFile("testdata/sample_ls.txt")
	if err != nil {
		t.Fatal(err)
	}
	rows := ParseLSL(string(b))
	if len(rows) != 11 {
		t.Fatalf("行数 got=%d want=11", len(rows))
	}
	var dirs, files int
	var sawSpaces, sawMD5 bool
	for _, r := range rows {
		if r.Kind == "D" {
			dirs++
		} else {
			files++
			if r.MD5 != "" {
				sawMD5 = true
			}
		}
		if strings.ContainsAny(r.Name, " ") {
			sawSpaces = true
		}
	}
	if dirs == 0 || files == 0 || !sawSpaces || !sawMD5 {
		t.Fatalf("覆盖不足 dirs=%d files=%d spaces=%v md5=%v", dirs, files, sawSpaces, sawMD5)
	}
	// 带空格 + MD5 的大文件行
	for _, r := range rows {
		if r.Kind == "F" && strings.Contains(r.Name, "[Hi-Res]") {
			if r.Size != "2.33GB" || r.MD5 != "1234567890abcdef1234567890abcdef" {
				t.Fatalf("Hi-Res 行解析错: %+v", r)
			}
			if !strings.Contains(r.Name, "96kHz／24bit FLAC].zip") {
				t.Fatalf("文件名被截断: %q", r.Name)
			}
			return
		}
	}
	t.Fatal("未找到 [Hi-Res] 文件行")
}

func TestHum2Num(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"275.53MB", 288914145}, // 275.53*1024*1024 截断
		{"8.12KB", 8314},
		{"1.00GB", 1073741824},
		{"2TB", 2199023255552},
		{"823B", 823},
		{"-", 0},
		{"", 0},
		{"1.5 MB", 1572864},
	}
	for _, c := range cases {
		if got := Hum2Num(c.in); got != c.want {
			t.Errorf("Hum2Num(%q)=%d want=%d", c.in, got, c.want)
		}
	}
}

func TestWalkerNested(t *testing.T) {
	// 模拟远端树：root/{a.txt, dir1/{b.md, sub/{c.zip}}}
	fs := map[string]string{
		"/root": realLSLMix(
			RawRow{Kind: "F", Name: "a.txt", Size: "1.00KB", Mtime: "2026-09-01 00:00:00", MD5: strings.Repeat("a1", 16)},
			RawRow{Kind: "D", Name: "dir1"}),
		"/root/dir1": realLSLMix(
			RawRow{Kind: "F", Name: "b.md", Size: "2.00KB", Mtime: "2026-09-01 00:00:00", MD5: strings.Repeat("b2", 16)},
			RawRow{Kind: "D", Name: "sub"}),
		"/root/dir1/sub": realLSLMix(
			RawRow{Kind: "F", Name: "c.zip", Size: "1.00MB", Mtime: "2026-09-01 00:00:00", MD5: strings.Repeat("c3", 16)}),
	}
	w := Walker{List: func(dir string) ([]RawRow, error) {
		out, ok := fs[dir]
		if !ok {
			t.Fatalf("意外列举 %s", dir)
		}
		return ParseLSL(out), nil
	}}
	mf, err := w.Walk("/root")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{}
	for _, m := range mf {
		paths = append(paths, m.Path)
	}
	want := "a.txt,dir1/b.md,dir1/sub/c.zip"
	if got := strings.Join(paths, ","); got != want {
		t.Fatalf("walk 结果 %q want %q", got, want)
	}
	if mf[2].Size != 1048576 {
		t.Fatalf("c.zip size = %d", mf[2].Size)
	}
}

func TestParseProgress(t *testing.T) {
	dl, total, speed, ok := ParseProgress("↓ 100.00MB/1.20GB 2.50MB/s")
	if !ok || dl != 104857600 || total != 1288490188 || speed != "2.50MB/s" {
		t.Fatalf("got dl=%d total=%d speed=%q ok=%v", dl, total, speed, ok)
	}
	if _, _, _, ok := ParseProgress("普通日志行"); ok {
		t.Fatal("普通行不应匹配")
	}
	// 无速度也要能算百分比
	dl, total, _, ok = ParseProgress("100KB/200KB")
	if !ok || dl != 102400 || total != 204800 {
		t.Fatalf("got %d/%d", dl, total)
	}
}

func TestJudgeOutcome(t *testing.T) {
	if oc, _ := JudgeOutcome("...下载结束, 总大小 1.2GB"); oc != OutcomeOK {
		t.Fatal("应判 OK")
	}
	if oc, _ := JudgeOutcome("以下文件下载失败:\n /a/b.zip"); oc != OutcomeFailed {
		t.Fatal("应判 Failed")
	}
	if oc, msg := JudgeOutcome("未匹配到路径"); oc != OutcomeMissing || msg == "" {
		t.Fatal("应判 Missing")
	}
	if oc, _ := JudgeOutcome("什么都没有"); oc != OutcomeUnknown {
		t.Fatal("应判 Unknown")
	}
}

// TestJudgeOutcomeFailureReason 失败原因要取真正的错误行：BaiduPCS-Go 的首行永远
// 是"[0] 提示: 当前下载最大并发量为…"，不能当成失败原因展示给用户。
func TestJudgeOutcomeFailureReason(t *testing.T) {
	out := "[0] 提示: 当前下载最大并发量为: 1, 下载缓存为: 65536\n" +
		"[0] 下载文件错误, locate download error: 403 forbidden\n" +
		"以下文件下载失败: \n /apps/x/a.zip\n"
	oc, msg := JudgeOutcome(out)
	if oc != OutcomeFailed {
		t.Fatalf("应判 Failed, got %v", oc)
	}
	if !strings.Contains(msg, "403") {
		t.Fatalf("应展示真实原因, got %q", msg)
	}
}

// TestShouldDownloadIncomplete 断点文件存在＝半成品，任何策略都要重下续传，
// 否则中断留下的截断文件会被 skip 策略永久当成"已同步"。
func TestShouldDownloadIncomplete(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "half.bin")
	if err := os.WriteFile(p, []byte(strings.Repeat("x", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	e := mkEntry("half.bin", "1.00KB", 1024, StatusPending)
	if ShouldDownload("skip", e, DefaultLocalProbe(p, false)) {
		t.Fatal("完整文件在 skip 下不应重下")
	}
	if err := os.WriteFile(p+DownloadingSuffix, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	lc := DefaultLocalProbe(p, false)
	if !lc.Incomplete {
		t.Fatal("应识别断点文件为未完成")
	}
	for _, mode := range []string{"skip", "md5", "size", "mtime", "overwrite"} {
		if !ShouldDownload(mode, e, lc) {
			t.Fatalf("%s 策略下半成品应重下", mode)
		}
	}
}

// TestWalkerRecordsFailedDir 子树列举失败要记录下来（清单不完整），否则镜像清理
// 会把该子树里的本地文件当成"源已删"删掉。
func TestWalkerRecordsFailedDir(t *testing.T) {
	w := Walker{List: func(dir string) ([]RawRow, error) {
		switch dir {
		case "/r":
			return []RawRow{
				{Kind: "F", Name: "a.txt", Size: "1.00KB"},
				{Kind: "D", Name: "bad"},
				{Kind: "D", Name: "good"},
			}, nil
		case "/r/bad":
			return nil, errors.New("获取目录信息失败")
		case "/r/good":
			return []RawRow{{Kind: "F", Name: "b.txt", Size: "2.00KB"}}, nil
		}
		return nil, nil
	}}
	mf, err := w.Walk("/r")
	if err != nil {
		t.Fatal(err)
	}
	if len(mf) != 2 || mf[0].Path != "a.txt" || mf[1].Path != "good/b.txt" {
		t.Fatalf("清单不符: %+v", mf)
	}
	if len(w.Failed) != 1 || w.Failed[0] != "/r/bad" {
		t.Fatalf("失败目录记录不符: %+v", w.Failed)
	}
}

func TestManifestShrank(t *testing.T) {
	if manifestShrank(2, 0) {
		t.Fatal("条目很少时不应判骤降")
	}
	if !manifestShrank(10, 4) {
		t.Fatal("10→4 应判骤降")
	}
	if manifestShrank(10, 5) {
		t.Fatal("10→5 不应判骤降")
	}
}

// ---------- 队列合并与策略 ----------
func testPrefs(mode string) Prefs {
	return Prefs{OverwriteMode: mode}
}

func mkEntry(path, sizeH string, size int64, status string) *FileEntry {
	return &FileEntry{Path: path, SizeH: sizeH, Size: size, Status: status, Staging: "/s1", Seq: 1}
}

func TestMergeFreshRound(t *testing.T) {
	dir := t.TempDir()
	q := &Queue{TaskID: "t1"}
	mf := []ManifestEntry{
		{Path: "a.txt", SizeH: "1.00KB", Size: 1024, Mtime: "2026-09-01 00:00:00", MD5: "aa"},
		{Path: "d/b.zip", SizeH: "1.00MB", Size: 1048576, Mtime: "2026-09-01 00:00:00", MD5: "bb"},
	}
	added, _ := q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("skip"), Local: dir})
	if added != 2 || len(q.Files) != 2 {
		t.Fatalf("added=%d files=%d", added, len(q.Files))
	}
	// 本地都不存在 → 全部 pending
	for _, f := range q.Files {
		if f.Status != StatusPending {
			t.Fatalf("%s 应 pending, got %s", f.Path, f.Status)
		}
	}
	// 第二轮：本地放好 a.txt 后 merge → a.txt done
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644)
	q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("skip"), Local: dir})
	if q.Entry("a.txt").Status != StatusDone || q.Entry("d/b.zip").Status != StatusPending {
		t.Fatalf("skip 策略: a.txt=%s b.zip=%s", q.Entry("a.txt").Status, q.Entry("d/b.zip").Status)
	}
}

func TestMergeRemoteChanged(t *testing.T) {
	dir := t.TempDir()
	q := &Queue{TaskID: "t1"}
	mf := []ManifestEntry{{Path: "a.bin", SizeH: "10.00KB", Size: 10240, Mtime: "2026-09-01 00:00:00", MD5: "aa"}}
	q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("md5"), Local: dir})
	os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 10240), 0o644) // 本地大小对，内容 md5 不同
	q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("md5"), Local: dir})
	if q.Entry("a.bin").Status != StatusPending {
		t.Fatalf("md5 策略远端变化应回 pending, got %s", q.Entry("a.bin").Status)
	}
	// size 策略：大小相同 → done
	q2 := &Queue{TaskID: "t2"}
	q2.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("size"), Local: dir})
	if e := q2.Entry("a.bin"); e.Status != StatusDone {
		t.Fatalf("size 策略同大小应 done, got %s", e.Status)
	}
}

func TestMergeRemoved(t *testing.T) {
	dir := t.TempDir()
	q := &Queue{TaskID: "t1"}
	mf := []ManifestEntry{{Path: "a.txt", SizeH: "1B", Size: 1}, {Path: "b.txt", SizeH: "1B", Size: 1}}
	q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("skip"), Local: dir})
	q.Files[0].Status = StatusDone
	// b.txt 从清单消失
	q.MergeManifest([]ManifestEntry{{Path: "a.txt", SizeH: "1B", Size: 1}},
		MergeOptions{Staging: "/s1", Prefs: testPrefs("skip"), Local: dir})
	if q.Entry("b.txt").Status != StatusRemoved {
		t.Fatalf("消失文件应 removed, got %s", q.Entry("b.txt").Status)
	}
	// 回来则恢复 pending
	q.MergeManifest(mf, MergeOptions{Staging: "/s2", Prefs: testPrefs("skip"), Local: dir})
	if q.Entry("b.txt").Status != StatusPending {
		t.Fatalf("复现文件应回 pending, got %s", q.Entry("b.txt").Status)
	}
}

// ---------- 筛选 / 勾选 / 优先级 ----------

func TestPassFilter(t *testing.T) {
	inc := NormExtList([]string{".MP4", "mkv", "", "mp4"})
	if len(inc) != 2 { // mp4(去重), mkv；空串忽略
		t.Fatalf("inc=%v", inc)
	}
	if !PassFilter(inc, nil, "video/a.MP4") || !PassFilter(inc, nil, "b.mkv") {
		t.Fatal("include 应通过")
	}
	if PassFilter(inc, nil, "c.txt") {
		t.Fatal("include 之外的应被过滤")
	}
	if PassFilter(nil, []string{"tmp"}, "d.TMP") {
		t.Fatal("exclude 应过滤")
	}
	if !PassFilter(nil, nil, "任意.file") {
		t.Fatal("无过滤条件应全通过")
	}
}

func TestExtOf(t *testing.T) {
	cases := map[string]string{
		"a/b/c.tar.gz": "gz", "file": "", ".bashrc": "", "X.HTML": "html",
	}
	for p, want := range cases {
		if got := ExtOf(p); got != want {
			t.Errorf("ExtOf(%q)=%q want %q", p, got, want)
		}
	}
}

func TestSelection(t *testing.T) {
	var nd, nr []string
	// 取消勾选目录 dir1
	nd, nr = ToggleSelection(nd, nr, "dir1", false)
	if SelectedFor(nd, nr, "dir1/a.txt") || SelectedFor(nd, nr, "dir1/sub/b.txt") {
		t.Fatal("dir1 下应全部未勾选")
	}
	if !SelectedFor(nd, nr, "other/c.txt") {
		t.Fatal("dir1 之外应保持勾选")
	}
	// 重新勾选单个文件 dir1/a.txt
	nd, nr = ToggleSelection(nd, nr, "dir1/a.txt", true)
	if !SelectedFor(nd, nr, "dir1/a.txt") {
		t.Fatal("a.txt 应重新勾选")
	}
	if SelectedFor(nd, nr, "dir1/sub/b.txt") {
		t.Fatal("b.txt 应保持未勾选")
	}
	// 重新勾选整个目录 → 例外清理
	nd, nr = ToggleSelection(nd, nr, "dir1", true)
	if !SelectedFor(nd, nr, "dir1/sub/b.txt") || len(nr) != 0 {
		t.Fatalf("整目录勾选后例外应清空: nd=%v nr=%v", nd, nr)
	}
}

func TestPriorityPick(t *testing.T) {
	q := &Queue{TaskID: "t"}
	for i, p := range []string{"a", "b", "c"} {
		q.Files = append(q.Files, &FileEntry{Path: p, Status: StatusPending, Seq: int64(i), Staging: "/s"})
	}
	// 默认按 Seq 先见先得
	if got := q.Pickable(Prefs{}); got.Path != "a" {
		t.Fatalf("默认顺序 got=%s", got.Path)
	}
	// c 提到最前
	q.Boost([]string{"c"})
	if got := q.Pickable(Prefs{}); got.Path != "c" {
		t.Fatalf("优先后 got=%s", got.Path)
	}
	// a 再提（同级按 seq：c(seq2) vs a(seq0) → a 先）
	q.Boost([]string{"a"})
	first := q.Pickable(Prefs{})
	q.Entry("a").Status = StatusDone
	second := q.Pickable(Prefs{})
	if first.Path != "a" || second.Path != "c" {
		t.Fatalf("a=%s c=%s", first.Path, second.Path)
	}
	// 未勾选/被过滤的不参与
	q2 := &Queue{TaskID: "t2"}
	q2.Files = []*FileEntry{{Path: "x", Status: StatusPending, Seq: 1}}
	prefs := Prefs{Deselected: []string{"x"}}
	if q2.Pickable(prefs) != nil {
		t.Fatal("未勾选不应被选中")
	}
	if !q2.HasWork() {
		t.Fatal("HasWork 应为 true（有 pending，只是没勾）")
	}
}

// ---------- 树构建 ----------

func TestBuildTree(t *testing.T) {
	q := &Queue{TaskID: "t"}
	mk := func(p string, size int64, status string) *FileEntry {
		return &FileEntry{Path: p, Size: size, Status: status, Staging: "/s"}
	}
	q.Files = []*FileEntry{
		mk("b.txt", 100, StatusDone),
		mk("dir/x.zip", 200, StatusPending),
		mk("dir/y.zip", 300, StatusActive),
		mk("dir/sub/z.rar", 50, StatusFiltered),
	}
	root := BuildTree(q.Files, Prefs{})
	if len(root.Children) != 2 || !root.Children[0].IsDir || root.Children[0].Name != "dir" {
		t.Fatalf("根下应先目录后文件: %+v", root.Children)
	}
	d := root.Children[0]
	if d.Stats.Total != 3 || d.Stats.Pending != 1 || d.Stats.Active != 1 || d.Stats.Filtered != 1 {
		t.Fatalf("dir 统计错: %+v", d.Stats)
	}
	if d.Stats.BytesTotal != 500 || d.Stats.BytesDone != 0 {
		t.Fatalf("dir 字节统计错: %+v", d.Stats)
	}
	if root.Stats.Total != 4 || root.Stats.BytesDone != 100 {
		t.Fatalf("根统计错: %+v", root.Stats)
	}
	// 目录部分勾选 → Selected=false, HasUnselected=true
	root2 := BuildTree(q.Files, Prefs{Deselected: []string{"dir/x.zip"}})
	if root2.Selected || !root2.Children[0].HasUnselected {
		t.Fatal("部分勾选状态错")
	}
	var yNode *TreeNode
	for _, c := range root2.Children[0].Children {
		if c.Name == "y.zip" {
			yNode = c
		}
	}
	if yNode == nil || !yNode.Selected {
		t.Fatal("y.zip 应选中")
	}
}

// ---------- 持久化 ----------

func TestQueueSaveLoad(t *testing.T) {
	dir := t.TempDir()
	q := &Queue{TaskID: "abc"}
	q.MergeManifest([]ManifestEntry{{Path: "a", SizeH: "1B", Size: 1}},
		MergeOptions{Staging: "/s", Prefs: testPrefs("skip"), Local: dir})
	if err := q.Save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := LoadQueue(dir, "abc")
	if err != nil || len(got.Files) != 1 || got.Files[0].Path != "a" {
		t.Fatalf("load: %v %+v", err, got)
	}
	// 损坏文件 → 空队列不报错
	os.WriteFile(QueuePath(dir, "abc"), []byte("{bad"), 0o644)
	got, err = LoadQueue(dir, "abc")
	if err != nil || len(got.Files) != 0 {
		t.Fatalf("损坏队列应重建: %v", err)
	}
	// 不存在 → 空队列
	got, err = LoadQueue(dir, "nope")
	if err != nil || got.TaskID != "nope" {
		t.Fatal("不存在应返回空队列")
	}
}

func TestStagingCleanup(t *testing.T) {
	q := &Queue{TaskID: "t", Stagings: []string{"/s1", "/s2"}}
	q.Files = []*FileEntry{
		{Path: "a", Status: StatusDone, Staging: "/s1"},
		{Path: "b", Status: StatusPending, Staging: "/s2"},
	}
	un := q.UnusedStagings()
	if len(un) != 1 || un[0] != "/s1" {
		t.Fatalf("unused=%v", un)
	}
	q.ForgetStaging("/s1")
	if len(q.Stagings) != 1 {
		t.Fatal("forget 失败")
	}
}

// ---------- 审计修复回归 ----------

func TestSafeRelPath(t *testing.T) {
	bad := []string{"", "/abs/x", "a/../b", "../x", "a//b", ".", "a/./b"}
	for _, p := range bad {
		if SafeRelPath(p) {
			t.Errorf("%q 应拒绝", p)
		}
	}
	good := []string{"a.txt", "Odoo/19/rpm/x.rpm", "中文 目录/文件.zip"}
	for _, p := range good {
		if !SafeRelPath(p) {
			t.Errorf("%q 应通过", p)
		}
	}
}

func TestMergeSkipsUnsafePath(t *testing.T) {
	dir := t.TempDir()
	q := &Queue{TaskID: "t1"}
	mf := []ManifestEntry{
		{Path: "../escape.txt", SizeH: "1B", Size: 1},
		{Path: "ok.txt", SizeH: "1B", Size: 1},
	}
	added, _ := q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("skip"), Local: dir})
	if added != 1 || q.Entry("../escape.txt") != nil || q.Entry("ok.txt") == nil {
		t.Fatalf("异常路径应被丢弃: added=%d files=%+v", added, q.Files)
	}
}

// TestMergeMD5CacheAvoidsRehash md5 策略下 size+mtime 未变时不得重复哈希本地文件
func TestMergeMD5CacheAvoidsRehash(t *testing.T) {
	dir := t.TempDir()
	q := &Queue{TaskID: "t1"}
	mf := []ManifestEntry{{Path: "a.bin", SizeH: "10.00KB", Size: 10240, Mtime: "2026-09-01 00:00:00", MD5: "aa"}}
	hashes := 0
	probe := func(p string, needMD5 bool) localFileState {
		if needMD5 {
			hashes++
		}
		return DefaultLocalProbe(p, needMD5)
	}
	q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("md5"), Local: dir, Probe: probe})
	os.WriteFile(filepath.Join(dir, "a.bin"), make([]byte, 10240), 0o644)
	q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("md5"), Local: dir, Probe: probe})
	first := hashes
	if first != 1 {
		t.Fatalf("本地出现后首轮应哈希 1 次, got %d", first)
	}
	// 第三轮：本地文件没动（size+mtime 同缓存）→ 不再哈希
	q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("md5"), Local: dir, Probe: probe})
	if hashes != first {
		t.Fatalf("缓存命中不应再哈希: %d -> %d", first, hashes)
	}
	// 本地文件变化 → 重新哈希
	if err := os.Chtimes(filepath.Join(dir, "a.bin"), time.Now(), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	q.MergeManifest(mf, MergeOptions{Staging: "/s1", Prefs: testPrefs("md5"), Local: dir, Probe: probe})
	if hashes != first+1 {
		t.Fatalf("文件变化后应重新哈希, got %d", hashes)
	}
}

func TestWalkDepthLimitRecorded(t *testing.T) {
	list := func(dir string) ([]RawRow, error) {
		if strings.Count(dir, "/d") >= 21 {
			return nil, fmt.Errorf("不应递归到这里")
		}
		return []RawRow{{Kind: "D", Name: "d"}}, nil
	}
	w := &Walker{List: list}
	if _, err := w.Walk("/root"); err != nil {
		t.Fatalf("根不应报错: %v", err)
	}
	if len(w.Failed) == 0 {
		t.Fatal("超深目录应记入 Failed（否则镜像删除安全闸门被绕过）")
	}
}

// TestClearPrioTargeted 取消优先必须只作用于指定路径（全局清空是旧行为的语义陷阱）
func TestClearPrioTargeted(t *testing.T) {
	q := &Queue{TaskID: "t"}
	q.Files = []*FileEntry{
		mkEntry("a.txt", "1B", 1, "pending"),
		mkEntry("b.txt", "1B", 1, "pending"),
		mkEntry("c.txt", "1B", 1, "pending"),
	}
	q.Boost([]string{"a.txt", "b.txt"})
	if n := q.ClearPrio([]string{"a.txt"}); n != 1 {
		t.Fatalf("应只清除 a.txt 的标记, got %d", n)
	}
	if q.Entry("a.txt").Prio != 0 || q.Entry("b.txt").Prio == 0 {
		t.Fatalf("b.txt 的优先级应保留: a=%d b=%d", q.Entry("a.txt").Prio, q.Entry("b.txt").Prio)
	}
	if n := q.ClearPrio(nil); n != 1 {
		t.Fatalf("空 paths 应清空剩余标记, got %d", n)
	}
}
