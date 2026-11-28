package sched

import (
	"testing"
	"time"
)

// TestNext 表驱动覆盖 daemon 实际会用到的 OnCalendar 子集。
// 重点回归：跨小时/跨天回绕（*:0/N 在整点最后一档之后、hourly）。
func TestNext(t *testing.T) {
	at := func(mo time.Month, d, h, mi, s int) time.Time {
		return time.Date(2026, mo, d, h, mi, s, 0, time.Local)
	}
	cases := []struct {
		expr string
		now  time.Time
		want time.Time
	}{
		// hourly = 下一个整点
		{"hourly", at(10, 27, 10, 15, 0), at(10, 27, 11, 0, 0)},
		{"hourly", at(10, 27, 23, 30, 0), at(10, 28, 0, 0, 0)},
		{"hourly", at(10, 27, 23, 59, 59), at(10, 28, 0, 0, 0)},

		// *:0/N 同小时内
		{"*:0/30", at(10, 27, 10, 15, 0), at(10, 27, 10, 30, 0)},
		{"*:0/30", at(10, 27, 10, 29, 59), at(10, 27, 10, 30, 0)},
		{"*:0/15", at(10, 27, 10, 1, 0), at(10, 27, 10, 15, 0)},

		// *:0/N 跨小时（最后一个档位之后必须进下一小时，而不是明天同一小时）
		{"*:0/30", at(10, 27, 18, 45, 0), at(10, 27, 19, 0, 0)},
		{"*:0/15", at(10, 27, 9, 45, 3), at(10, 27, 10, 0, 0)},
		{"*:0/7", at(10, 27, 10, 57, 0), at(10, 27, 11, 0, 0)},

		// *:0/N 跨天
		{"*:0/30", at(10, 27, 23, 30, 5), at(10, 28, 0, 0, 0)},
		{"*:0/30", at(10, 27, 23, 59, 59), at(10, 28, 0, 0, 0)},

		// 每天固定时刻
		{"daily", at(10, 27, 10, 15, 0), at(10, 28, 0, 0, 0)},
		{"*-*-* 18:00:00", at(10, 27, 10, 15, 0), at(10, 27, 18, 0, 0)},
		{"*-*-* 18:00:00", at(10, 27, 18, 0, 0), at(10, 28, 18, 0, 0)},
		{"*-*-* 00:00:01", at(10, 27, 23, 59, 59), at(10, 28, 0, 0, 1)},

		// 小时步进
		{"*-*-* 00/6:00:00", at(10, 27, 7, 0, 0), at(10, 27, 12, 0, 0)},
		{"*-*-* 00/6:30:00", at(10, 27, 12, 29, 0), at(10, 27, 12, 30, 0)},
		{"*-*-* 00/6:30:00", at(10, 27, 12, 30, 0), at(10, 27, 18, 30, 0)},
	}
	for _, c := range cases {
		got, err := Next(c.expr, c.now)
		if err != nil {
			t.Fatalf("%s @ %s: 意外错误 %v", c.expr, c.now.Format(time.RFC3339), err)
		}
		if !got.Equal(c.want) {
			t.Fatalf("%s @ %s: got %s want %s", c.expr,
				c.now.Format("01-02 15:04:05"), got.Format("01-02 15:04:05"), c.want.Format("01-02 15:04:05"))
		}
	}
}

// TestNextAlwaysAdvances 任意表达式返回的下一次必须严格晚于 after
func TestNextAlwaysAdvances(t *testing.T) {
	start := time.Date(2026, 10, 27, 0, 0, 0, 0, time.Local)
	for _, expr := range []string{"hourly", "daily", "*:0/5", "*:0/30", "*-*-* 18:00:00", "*-*-* 00/4:15:00"} {
		for i := 0; i < 48*60; i += 7 { // 一天内每 7 分钟采样
			now := start.Add(time.Duration(i) * time.Minute)
			next, err := Next(expr, now)
			if err != nil {
				t.Fatalf("%s: %v", expr, err)
			}
			if !next.After(now) {
				t.Fatalf("%s @ %s: next %s 未前进", expr, now, next)
			}
			// 最小间隔不应超过一个周期（防止再次出现"跳到明天"的回绕）
			if limit := maxGap(expr); next.Sub(now) > limit {
				t.Fatalf("%s @ %s: 间隔 %v 超过预期上限 %v", expr, now.Format("01-02 15:04"), next.Sub(now), limit)
			}
		}
	}
}

func maxGap(expr string) time.Duration {
	switch expr {
	case "hourly":
		return time.Hour
	case "daily":
		return 24 * time.Hour
	case "*:0/5":
		return 5 * time.Minute
	case "*:0/30":
		return 30 * time.Minute
	case "*-*-* 18:00:00", "*-*-* 00/4:15:00":
		return 24 * time.Hour
	}
	return 24 * time.Hour
}

func TestNextUnsupported(t *testing.T) {
	for _, expr := range []string{"weekly", "*-*-* 18:00:00/5", "*:5/0", "*:0/60", "bogus"} {
		if _, err := Next(expr, time.Now()); err == nil {
			t.Fatalf("%q 应返回 unsupported", expr)
		}
	}
}

func TestNextRejectsOutOfRange(t *testing.T) {
	for _, expr := range []string{"*-*-* 25:00:00", "*-*-* 18:75:00", "*-*-* 18:00:99", "*-*-* 30/2:00", "*-*-* -1:00:00"} {
		if _, err := Next(expr, time.Now()); err == nil {
			t.Fatalf("%q 应被拒绝（systemd 也会拒绝，headless 不能静默归一化）", expr)
		}
	}
}
