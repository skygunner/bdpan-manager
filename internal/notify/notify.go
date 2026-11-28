//go:build !windows

// Package notify 桌面通知（libnotify / notify-send）
package notify

import (
	"os/exec"
	"strconv"
)

// Send 发送桌面通知，timeoutMs 为显示时长（如 10000 = 10 秒倒计时）
func Send(title, body string, timeoutMs int) error {
	if timeoutMs <= 0 {
		timeoutMs = 10000
	}
	cmd := exec.Command("notify-send", "-t", strconv.Itoa(timeoutMs), "-a", "bdpan-sync", title, body)
	return cmd.Run()
}
