// bpan.go —— BaiduPCS-Go CLI 封装：命令执行、成败标记判断（v4.0.x 退出码恒为 0）、
// 下载进度流式解析与抢占。
package engine

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// BPan BaiduPCS-Go 调用器（Bin 为空时由调用方定位）
type BPan struct {
	Bin string
	Dir string // 可选：子进程工作目录
}

func (b *BPan) cmd(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, b.Bin, args...)
	// Env 赋值是整体替换：必须基于当前环境追加，否则丢 HOME/PATH 等
	c.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	if b.Dir != "" {
		c.Dir = b.Dir
	}
	return c
}

func (b *BPan) run(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	out, err := b.cmd(ctx, args...).CombinedOutput()
	return string(out), err
}

// QuotaOK 登录/网络预检（输出含「总空间」即成功）
func (b *BPan) QuotaOK(ctx context.Context) error {
	out, _ := b.run(ctx, 60*time.Second, "quota")
	if strings.Contains(out, "总空间") {
		return nil
	}
	return fmt.Errorf("BaiduPCS-Go 未登录或网络异常（quota 预检失败）: %s", firstLine(out))
}

// Mkdir 创建网盘目录
func (b *BPan) Mkdir(ctx context.Context, dir string) error {
	out, _ := b.run(ctx, 60*time.Second, "mkdir", dir)
	if strings.Contains(out, "创建目录成功") {
		return nil
	}
	return fmt.Errorf("创建网盘目录失败: %s: %s", dir, firstLine(out))
}

// Transfer 转存分享链接（BaiduPCS-Go 转存到其持久工作目录；输出标记「成功, 保存了」）
func (b *BPan) Transfer(ctx context.Context, shareURL string) (string, error) {
	out, _ := b.run(ctx, 10*time.Minute, "transfer", shareURL)
	if strings.Contains(out, "成功, 保存了") {
		return out, nil
	}
	return out, fmt.Errorf("转存失败（分享可能已失效、密码错误或触发风控）: %s", firstLine(out))
}

// CD 切换 BaiduPCS-Go 的持久工作目录并用 pwd 校验（transfer 转存到该目录）
func (b *BPan) CD(ctx context.Context, dir string) error {
	if _, err := b.run(ctx, 30*time.Second, "cd", dir); err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	out, _ := b.run(ctx, 30*time.Second, "pwd")
	if strings.Contains(out, dir) {
		return nil
	}
	return fmt.Errorf("切换工作目录失败（当前: %s）", firstLine(out))
}

// DownloadingSuffix BaiduPCS-Go 的断点续传状态文件后缀：它存在说明目标文件是
// 未完成的半成品（进程被中断后目标路径上会留下已写入的部分）。
const DownloadingSuffix = ".BaiduPCS-Go-downloading"

// LS 列目录（解析见 ParseLSL）。无表头的输出视为失败：BaiduPCS-Go 出错时退出码
// 仍为 0，不能把错误文本当成空目录交给清单合并。
func (b *BPan) LS(ctx context.Context, dir string) (string, error) {
	out, err := b.run(ctx, 120*time.Second, "ls", "-l", dir)
	if err != nil {
		return out, err
	}
	if !hasLSHeader(out) {
		return out, fmt.Errorf("列举 %s 失败: %s", dir, firstLine(out))
	}
	return out, nil
}

// RM 删除网盘目录（尽力而为）
func (b *BPan) RM(ctx context.Context, dir string) {
	_, _ = b.run(ctx, 5*time.Minute, "rm", dir)
}

// ResetCD 把 BaiduPCS-Go 的持久工作目录复位到根（其配置会记住 cd，同 v1.0 trap）
func (b *BPan) ResetCD() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = b.cmd(ctx, "cd", "/").Run()
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i > 0 {
		s = s[:i]
	}
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

// ---------- 下载输出解析 ----------

var (
	progRe  = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*(KB|MB|GB|TB|B)\s*/\s*([0-9]+(?:\.[0-9]+)?)\s*(KB|MB|GB|TB|B)`)
	speedRe = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?\s*[KMGT]?B/s`)
)

// ParseProgress 从一行下载输出中解析 "↓ 100.00MB/1.20GB 2.50MB/s"。
// 返回 已下载字节, 总字节, 速度文本；未匹配时 ok=false。
func ParseProgress(line string) (dl, total int64, speed string, ok bool) {
	m := progRe.FindStringSubmatch(line)
	if m == nil {
		return 0, 0, "", false
	}
	dl = Hum2Num(m[1] + m[2])
	total = Hum2Num(m[3] + m[4])
	if sp := speedRe.FindString(line); sp != "" {
		speed = sp
	}
	return dl, total, speed, true
}

// DownloadOutcome 一次下载的成败判定（同 v1.0 dl_out_ok：退出码不可信，看输出标记）
type DownloadOutcome int

const (
	OutcomeUnknown DownloadOutcome = iota
	OutcomeOK                      // "下载结束"
	OutcomeFailed                  // "以下文件下载失败"
	OutcomeMissing                 // "未匹配到路径"
)

// JudgeOutcome 汇总整段下载输出。
// 注意：远端路径不存在时 `d` 不打印任何标记、退出码仍为 0，只看输出会误判成功，
// 调用方必须再核对本地文件（见 run.go downloadOne）。
func JudgeOutcome(out string) (DownloadOutcome, string) {
	switch {
	case strings.Contains(out, "未匹配到路径"):
		return OutcomeMissing, "远端路径不存在"
	case strings.Contains(out, "以下文件下载失败"):
		return OutcomeFailed, failureReason(out)
	case strings.Contains(out, "下载结束"):
		return OutcomeOK, ""
	}
	return OutcomeUnknown, "输出无成败标记"
}

// failureReason 从下载输出里挑一条真正的失败原因。BaiduPCS-Go 的失败明细形如
// "[0] 下载文件错误, xxx"，而首行永远是"[0] 提示: 当前下载最大并发量为…"，
// 所以不能简单取第一条非标记行。
func failureReason(out string) string {
	fallback := ""
	for _, ln := range strings.Split(strings.ReplaceAll(out, "\r", "\n"), "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.Contains(t, "下载结束") || strings.Contains(t, "以下文件下载失败") {
			continue
		}
		if strings.Contains(t, "失败") || strings.Contains(t, "错误") || strings.Contains(t, "error") {
			return clipLine(t)
		}
		if strings.HasPrefix(t, "[") && !strings.Contains(t, "提示:") {
			fallback = t // 形如 "[0] xxx" 的进程输出，作为兜底
		}
	}
	if fallback != "" {
		return clipLine(fallback)
	}
	return "下载失败（输出无明细）"
}

func clipLine(s string) string {
	// 按 rune 截断（160 与 firstLine 一致），避免切坏中文
	if r := []rune(s); len(r) > 160 {
		return string(r[:160]) + "…"
	}
	return s
}

// ---------- 单文件下载进程 ----------

// DownloadProc 一次单文件下载的进程句柄；支持 SIGINT 抢占（BaiduPCS-Go 收到
// SIGINT 会保存断点退出，留下 .BaiduPCS-Go-downloading 续传标记）。
type DownloadProc struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc

	mu         sync.Mutex
	buf        strings.Builder
	done       chan struct{} // 进程退出且输出排干
	outcomeErr error
}

// StartDownload 启动单文件下载：d '<remote>' --saveto '<saveto>' [--ow]。
// onSegment 收到 \r / \n 分隔的每个输出片段（进度条用 \r 刷新同一行，每个片段
// 即一次最新状态，无需自行做终端覆盖语义）。
func (b *BPan) StartDownload(onSegment func(string), remote, saveto string, ow bool) (*DownloadProc, error) {
	args := []string{"d", remote, "--saveto", saveto}
	if ow {
		args = append(args, "--ow")
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := b.cmd(ctx, args...)
	stdout, err := c.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	c.Stderr = c.Stdout
	if err := c.Start(); err != nil {
		cancel()
		return nil, err
	}
	p := &DownloadProc{cmd: c, cancel: cancel, done: make(chan struct{})}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		p.drain(stdout, onSegment)
	}()
	go func() {
		defer close(p.done)
		<-drained // 必须先排干管道再 Wait（StdoutPipe 语义）
		p.outcomeErr = c.Wait()
	}()
	return p, nil
}

func (p *DownloadProc) drain(r io.Reader, onSegment func(string)) {
	br := bufio.NewReaderSize(r, 64*1024)
	var seg []byte
	flush := func() {
		if len(seg) > 0 && onSegment != nil {
			p.mu.Lock()
			p.buf.WriteString(string(seg))
			p.buf.WriteByte('\n')
			p.mu.Unlock()
			onSegment(string(seg))
		} else if len(seg) > 0 {
			p.mu.Lock()
			p.buf.WriteString(string(seg))
			p.buf.WriteByte('\n')
			p.mu.Unlock()
		}
		seg = seg[:0]
	}
	for {
		ch, err := br.ReadByte()
		if err != nil {
			flush()
			return
		}
		if ch == '\r' || ch == '\n' {
			flush()
			continue
		}
		seg = append(seg, ch)
	}
}

// Done 下载是否已结束
func (p *DownloadProc) Done() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// Wait 等待结束，返回完整输出（\r 已展开为换行）与进程错误
func (p *DownloadProc) Wait() (string, error) {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.buf.String(), p.outcomeErr
}

// Interrupt 抢占：SIGINT（优雅断点保存）；调用后用 Wait 收尾
func (p *DownloadProc) Interrupt() {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Signal(syscall.SIGINT)
	}
}

// Kill 强杀（SIGINT 后迟迟不退时的兜底）；调用后用 Wait 收尾
func (p *DownloadProc) Kill() {
	p.cancel() // CommandContext → SIGKILL
}
