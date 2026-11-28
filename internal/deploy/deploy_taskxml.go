// deploy_taskxml.go —— Windows 计划任务 XML 生成（纯函数，跨平台可单测；
// 注册/删除等有副作用的操作在 deploy_windows.go）
package deploy

import (
	"encoding/binary"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"bdpanmanager/internal/store"
)

// SchedSpec OnCalendar 子集 → Task Scheduler 触发器参数
type SchedSpec struct {
	Kind   string // "repeat"（每天起点+间隔重复）| "daily"（每天定点）
	StartH int
	StartM int
	EveryM int // repeat：间隔分钟（60 的倍数不强制）
}

var (
	reRepeat = regexp.MustCompile(`^\*-\*-\* (\d+)/(\d+):(\d+)(?::(\d+))?$`)
	reDaily  = regexp.MustCompile(`^\*-\*-\* (\d+):(\d+)(?::(\d+))?$`)
	reMin    = regexp.MustCompile(`^\*:0/(\d+)$`)
)

// ParseSchedule 解析支持的频次子集（与前端组合器/预设一致）
func ParseSchedule(expr string) (SchedSpec, error) {
	e := strings.TrimSpace(expr)
	bad := func() (SchedSpec, error) {
		return SchedSpec{}, fmt.Errorf("Windows 版不支持的频次表达式: %q", expr)
	}
	validHM := func(h, m int) bool { return h >= 0 && h <= 23 && m >= 0 && m <= 59 }
	if m := reMin.FindStringSubmatch(e); m != nil {
		n, _ := strconv.Atoi(m[1])
		if n < 1 || n > 59 {
			return bad()
		}
		return SchedSpec{Kind: "repeat", StartH: 0, StartM: 0, EveryM: n}, nil
	}
	if e == "hourly" {
		return SchedSpec{Kind: "repeat", StartH: 0, StartM: 0, EveryM: 60}, nil
	}
	if m := reRepeat.FindStringSubmatch(e); m != nil {
		h, _ := strconv.Atoi(m[1])
		step, _ := strconv.Atoi(m[2])
		mm, _ := strconv.Atoi(m[3])
		if !validHM(h, mm) || step < 1 {
			return bad()
		}
		return SchedSpec{Kind: "repeat", StartH: h, StartM: mm, EveryM: step * 60}, nil
	}
	if e == "daily" {
		return SchedSpec{Kind: "daily", StartH: 0, StartM: 0}, nil
	}
	if m := reDaily.FindStringSubmatch(e); m != nil {
		h, _ := strconv.Atoi(m[1])
		mm, _ := strconv.Atoi(m[2])
		if !validHM(h, mm) {
			return bad()
		}
		return SchedSpec{Kind: "daily", StartH: h, StartM: mm}, nil
	}
	return bad()
}

// TaskSchedulerXML 生成计划任务 XML（纯函数，可单测）
func TaskSchedulerXML(t store.Task, engineBin string) (string, error) {
	spec, err := ParseSchedule(t.Schedule)
	if err != nil {
		return "", err
	}
	p2 := func(x int) string { return fmt.Sprintf("%02d", x) }
	startBoundary := time.Now().Format("2006-01-02T") + p2(spec.StartH) + ":" + p2(spec.StartM) + ":00"

	var trigger string
	if spec.Kind == "daily" {
		trigger = fmt.Sprintf(`    <CalendarTrigger>
      <StartBoundary>%s</StartBoundary>
      <Enabled>true</Enabled>
      <RandomDelay>PT2M</RandomDelay>
      <ScheduleByDay>
        <DaysInterval>1</DaysInterval>
      </ScheduleByDay>
    </CalendarTrigger>`, startBoundary)
	} else {
		trigger = fmt.Sprintf(`    <TimeTrigger>
      <StartBoundary>%s</StartBoundary>
      <Enabled>true</Enabled>
      <Repetition>
        <Interval>PT%dM</Interval>
        <Duration>P1D</Duration>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
    </TimeTrigger>`, startBoundary, spec.EveryM)
	}

	_ = sanitizeUnitText(t.Name) // 任务名仅用于展示，XML 里不含
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers>
%s
    <LogonTrigger>
      <Enabled>true</Enabled>
    </LogonTrigger>
  </Triggers>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <StartWhenAvailable>true</StartWhenAvailable>
    <ExecutionTimeLimit>P1D</ExecutionTimeLimit>
    <RestartOnFailure>
      <Interval>PT5M</Interval>
      <Count>3</Count>
    </RestartOnFailure>
    <Enabled>%t</Enabled>
  </Settings>
  <Actions>
    <Exec>
      <Command>%s</Command>
      <Arguments>--sync-task %s</Arguments>
    </Exec>
  </Actions>
</Task>
`, trigger, t.Enabled, engineBin, t.ID), nil
}

// writeUTF16 schtasks /XML 要求 UTF-16（与 XML 声明一致）
// WriteTaskXML 以 UTF-16（含 BOM）写计划任务 XML，与声明一致；schtasks /XML 要求
func WriteTaskXML(path, s string) error { return writeUTF16(path, s) }

func writeUTF16(path, s string) error {
	us := utf16.Encode([]rune(s))
	buf := make([]byte, 2+len(us)*2)
	binary.LittleEndian.PutUint16(buf[0:2], 0xFEFF) // BOM
	for i, u := range us {
		binary.LittleEndian.PutUint16(buf[2+i*2:], u)
	}
	return os.WriteFile(path, buf, 0o644)
}
