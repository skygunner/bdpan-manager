// tui.go —— 全屏终端管理界面入口（internal/tui 承载实现）
package headless

import (
	"fmt"
	"os"

	"bdpanmanager/internal/tui"
)

func cmdTUI(app *App, args []string) int {
	code, err := tui.Run(tui.Deps{Store: app.store, Paths: app.paths})
	if err != nil {
		fmt.Fprintln(os.Stderr, "TUI:", err)
		return 1
	}
	return code
}
