package engine

import (
	"context"
	"fmt"
	"net"
	"time"
)

// waitForNetwork 等待百度网盘的域名和 HTTPS 端口可达，避免开机网络尚未就绪时立即失败。
func waitForNetwork(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return waitForConnection(ctx, 5*time.Second, func(ctx context.Context) error {
		conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", "pcs.baidu.com:443")
		if err == nil {
			conn.Close()
		}
		return err
	})
}

func waitForConnection(ctx context.Context, interval time.Duration, connect func(context.Context) error) error {
	for {
		if err := connect(ctx); err == nil {
			return nil
		} else if ctx.Err() != nil {
			return fmt.Errorf("%w: %v", ctx.Err(), err)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
