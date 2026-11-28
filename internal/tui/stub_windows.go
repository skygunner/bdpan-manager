//go:build windows

// Package tui Windows 暂不提供 TUI（终端 raw mode/信号语义差异）；
// headless tui 子命令会返回提示，GUI 与 sync/daemon 完整可用。
package tui

import "fmt"

// Deps 与非 Windows 版同构（占位）
type Deps struct {
	Store  interface{}
	Paths  interface{}
}

func Run(d Deps) (int, error) { return 1, fmt.Errorf("Windows 版暂不支持 TUI，请使用 GUI 或 bdpan-headless sync") }
