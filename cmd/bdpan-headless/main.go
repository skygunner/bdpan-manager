// bdpan-headless 纯 Go 无 GUI 引擎（CGO_ENABLED=0 可静态编译，服务器/Docker 用）
package main

import (
	"os"

	"bdpanmanager/internal/headless"
)

func main() {
	os.Exit(headless.Main(os.Args[1:]))
}
