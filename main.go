package main

import (
	"context"
	"embed"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"bdpanmanager/internal/deploy"
	"bdpanmanager/internal/engine"
	"bdpanmanager/internal/store"
)

//go:embed all:frontend/dist
var assets embed.FS

var (
	appVersion = "1.1.0"
	appCommit  = "unknown"
	appDate    = "unknown"
)

func fullVersion() string {
	return fmt.Sprintf("%s (%s, built %s)", appVersion, appCommit, appDate)
}

func main() {
	if len(os.Args) > 1 {
		switch {
		case os.Args[1] == "--check":
			os.Exit(runSelfCheck())
		case os.Args[1] == "--version":
			fmt.Println("bdpan-manager", fullVersion())
			return
		case os.Args[1] == "--sync-task" && len(os.Args) > 2:
			// 引擎模式：systemd 单元 ExecStart 直接执行本二进制（与 headless 同引擎）
			os.Exit(runSyncTask(os.Args[2]))
		}
	}

	app := NewApp(appVersion)
	err := wails.Run(&options.App{
		Title:            "bdpan-sync 下载管理器",
		Width:            1200,
		Height:           800,
		MinWidth:         980,
		MinHeight:        640,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 22, G: 24, B: 29, A: 1},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind:             []interface{}{app},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
}

// runSyncTask 以引擎模式跑一个任务（--sync-task <id>；日志同时进 stdout/journald
// 与任务日志文件）
func runSyncTask(id string) int {
	app := NewApp(fullVersion())
	st, err := store.Open()
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置打开失败:", err)
		return 1
	}
	app.store = st
	t, ok := st.Task(id)
	if !ok {
		fmt.Fprintln(os.Stderr, "任务不存在:", id)
		return 1
	}
	// v1.0 bash 单元自动迁移
	if n := deploy.MigrateUnits(deploy.NewPaths(), st); n > 0 {
		fmt.Printf("已迁移 %d 个旧版任务单元到引擎模式\n", n)
	}
	cfg := deploy.EngineConfig(deploy.NewPaths(), st, t, st.Settings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	go func() {
		<-sig
		cancel()
	}()
	return engine.Run(ctx, cfg)
}
