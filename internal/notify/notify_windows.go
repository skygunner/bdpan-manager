//go:build windows

// Package notify Windows 桌面通知：System.Windows.Forms 气泡（Win10/11 自动转 Toast）。
// 不依赖第三方模块；进程 fire-and-forget，不阻塞引擎收尾。
package notify

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func psEscape(s string) string { return strings.ReplaceAll(s, "'", "''") }

// Send 发送桌面通知，timeoutMs 为显示时长
func Send(title, body string, timeoutMs int) error {
	if timeoutMs <= 0 {
		timeoutMs = 10000
	}
	secs := timeoutMs / 1000
	if secs < 4 {
		secs = 4
	}
	script := fmt.Sprintf(`Add-Type -AssemblyName System.Windows.Forms,System.Drawing;`+
		`$n=New-Object System.Windows.Forms.NotifyIcon;`+
		`$n.Icon=[System.Drawing.SystemIcons]::Information;$n.Visible=$true;`+
		`$n.ShowBalloonTip(%d,'%s','%s',[System.Windows.Forms.ToolTipIcon]::Info);`+
		`Start-Sleep -Seconds %d;$n.Dispose()`,
		secs, psEscape(title), psEscape(body), secs)
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	return cmd.Start() // 异步：气泡进程自行退出
}

var _ = strconv.Itoa
