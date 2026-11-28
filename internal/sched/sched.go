// Package sched OnCalendar 子集解析（headless/daemon 用，不依赖 systemd-analyze）
// 支持：*:0/N（每 N 分钟）、hourly、daily、*-*-* HH:MM[:SS]、*-*-* H/N:MM[:SS]
// 其余表达式返回 unsupported，由调用方提示改用外部 cron + `sync` 命令
package sched

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Next 返回 expr 在 after 之后的下一个触发时刻；unsupported 返回错误
func Next(expr string, after time.Time) (time.Time, error) {
	e := strings.TrimSpace(expr)
	switch {
	case e == "hourly":
		// systemd: hourly == *-*-* *:00:00 → 下一个整点（不是下一个零点）
		return time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), 0, 0, 0, after.Location()).
			Add(time.Hour), nil
	case e == "daily" || e == "*-*-* 00:00:00" || e == "*-*-* 00:00":
		return nextAt(after, 0, 0, 0), nil
	}
	// *:0/N
	if strings.HasPrefix(e, "*:0/") {
		n, err := strconv.Atoi(strings.TrimPrefix(e, "*:0/"))
		if err != nil || n <= 0 || n > 59 {
			return time.Time{}, fmt.Errorf("非法分钟步进: %s", e)
		}
		return nextMinuteStep(after, n), nil
	}
	// *-*-* ...
	if strings.HasPrefix(e, "*-*-*") {
		tod := strings.TrimSpace(strings.TrimPrefix(e, "*-*-*"))
		parts := strings.Split(tod, ":")
		if len(parts) < 2 || len(parts) > 3 {
			return time.Time{}, fmt.Errorf("不支持的时间部分: %s", tod)
		}
		hh := parts[0]
		mm := parts[1]
		ss := 0
		if len(parts) == 3 {
			v, err := strconv.Atoi(parts[2])
			if err != nil {
				return time.Time{}, fmt.Errorf("非法秒: %s", parts[2])
			}
			ss = v
		}
		// 分钟必须为定值
		minute, err := strconv.Atoi(mm)
		if err != nil || minute < 0 || minute > 59 {
			return time.Time{}, fmt.Errorf("不支持的分钟字段: %s", mm)
		}
		if ss < 0 || ss > 59 {
			return time.Time{}, fmt.Errorf("非法秒: %d", ss)
		}
		// 小时: 定值 或 H/N
		if h, err := strconv.Atoi(hh); err == nil {
			if h < 0 || h > 23 {
				return time.Time{}, fmt.Errorf("非法小时: %s", hh)
			}
			return nextAt(after, h, minute, ss), nil
		}
		if strings.Contains(hh, "/") {
			hp := strings.SplitN(hh, "/", 2)
			start, err1 := strconv.Atoi(hp[0])
			step, err2 := strconv.Atoi(hp[1])
			if err1 != nil || err2 != nil || step <= 0 || start < 0 || start > 23 {
				return time.Time{}, fmt.Errorf("非法小时步进: %s", hh)
			}
			hours := hoursList(start, step)
			if len(hours) == 0 {
				return time.Time{}, fmt.Errorf("小时步进无有效时刻: %s", hh)
			}
			return nextDailySlots(after, hours, minute, ss), nil
		}
		return time.Time{}, fmt.Errorf("不支持的小时字段: %s", hh)
	}
	return time.Time{}, fmt.Errorf("headless 守护模式不支持该 OnCalendar 子集: %s（建议用外部 cron + `bdpan-headless sync`）", e)
}

func hoursList(start, step int) []int {
	var out []int
	for h := start; h < 24; h += step {
		out = append(out, h)
	}
	return out
}

// nextAt 之后的下一个“每天 H:M:S”
func nextAt(after time.Time, h, m, s int) time.Time {
	t := time.Date(after.Year(), after.Month(), after.Day(), h, m, s, 0, after.Location())
	if !t.After(after) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// nextDailySlots 之后的下一个“每天在 hours 列表的整点 M:S”
func nextDailySlots(after time.Time, hours []int, m, s int) time.Time {
	for d := 0; d < 2; d++ {
		day := time.Date(after.Year(), after.Month(), after.Day(), 0, 0, 0, 0, after.Location()).AddDate(0, 0, d)
		for _, h := range hours {
			t := time.Date(day.Year(), day.Month(), day.Day(), h, m, s, 0, after.Location())
			if t.After(after) {
				return t
			}
		}
	}
	return after.Add(24 * time.Hour)
}

// nextMinuteStep "*:0/N"：每天每小时的第 0,N,2N… 分
func nextMinuteStep(after time.Time, n int) time.Time {
	// 跨天必须从 00:00 重新扫描整天（不能沿用 after 的小时，否则 18:45 的下一档
	// 会被算成"明天 18:00"，等于漏掉一整天）
	day := time.Date(after.Year(), after.Month(), after.Day(), 0, 0, 0, 0, after.Location())
	for d := 0; d < 2; d++ {
		base := day.AddDate(0, 0, d)
		for h := 0; h < 24; h++ {
			for m := 0; m < 60; m += n {
				t := base.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
				if t.After(after) {
					return t
				}
			}
		}
	}
	return after.Add(time.Hour)
}

// Supported 该表达式是否在子集内
func Supported(expr string) bool {
	_, err := Next(expr, time.Now())
	return err == nil
}
