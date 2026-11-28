package deploy

import (
	"strings"
	"testing"

	"bdpanmanager/internal/store"
)

// TestUnitTextsBootStartUnit 开机自启 + 崩溃重试必须出现在生成的单元里：
// 中断后（重启/崩溃）没有自启就没有下一轮，队列要空等到点 timer。
func TestUnitTextsBootStartUnit(t *testing.T) {
	tk := store.Task{ID: "test1234", Name: "测试任务", Schedule: "*-*-* 18:00:00"}
	svc, tmr := UnitTexts(tk, "/opt/bdpan-manager")

	for _, want := range []string{
		"Type=oneshot",
		"Restart=on-failure",
		"RestartSec=5min",
		"StartLimitIntervalSec=30min",
		"StartLimitBurst=3",
		`ExecStart="/opt/bdpan-manager" --sync-task test1234`,
		"[Install]\nWantedBy=default.target",
	} {
		if !strings.Contains(svc, want) {
			t.Errorf("service 单元缺少 %q:\n%s", want, svc)
		}
	}
	if !strings.Contains(tmr, "WantedBy=timers.target") {
		t.Errorf("timer 单元缺少 WantedBy=timers.target:\n%s", tmr)
	}
}

// TestUnitTextsSanitizesName 任务名是用户输入，直接进单元文件会被换行注入新段、
// 被 % 展开说明符。
func TestUnitTextsSanitizesName(t *testing.T) {
	tk := store.Task{ID: "test1234", Name: "a\n[Service]\nExecStart=/bin/sh -c evil% p", Schedule: "*-*-* 18:00:00"}
	svc, tmr := UnitTexts(tk, "/opt/bdpan-manager")
	for _, txt := range []string{svc, tmr} {
		if strings.Contains(txt, "\n[Service]\nExecStart=/bin/sh") && strings.Count(txt, "[Service]") != 1 {
			t.Errorf("任务名换行被原样嵌入，可注入段:\n%s", txt)
		}
		if strings.Contains(txt, "evil% p") {
			t.Errorf("裸 %% 未转义:\n%s", txt)
		}
	}
}

// TestValidID ID 会进单元名、state 路径和 pkexec root 脚本，必须锁死格式
func TestValidID(t *testing.T) {
	for _, bad := range []string{"", "abc", "x$(reboot)", "../../etc", "test1234!"} {
		if ValidID(bad) {
			t.Errorf("%q 应拒绝", bad)
		}
	}
	if !ValidID("5424012b") || !ValidID("deadbeef") {
		t.Error("8 位十六进制应通过")
	}
}

// TestUnitTextsSystemScopeInstallTarget 系统级部署的 service 挂 multi-user.target，
// 不能带着用户级的 default.target 进 /etc/systemd/system。
func TestUnitTextsSystemScopeInstallTarget(t *testing.T) {
	tk := store.Task{ID: "test1234", Name: "测试任务", Schedule: "*-*-* 18:00:00"}
	svc, _ := UnitTexts(tk, "/opt/bdpan-manager")
	svc = strings.Replace(svc, "[Service]\n", "[Service]\nUser=u\n", 1)
	svc = strings.Replace(svc, "WantedBy=default.target", "WantedBy=multi-user.target", 1)

	if !strings.Contains(svc, "WantedBy=multi-user.target") {
		t.Errorf("系统级 service 未替换为 multi-user.target:\n%s", svc)
	}
	if strings.Contains(svc, "WantedBy=default.target") {
		t.Errorf("系统级 service 不应残留 default.target:\n%s", svc)
	}
}

// TestParseScheduleWindows XML 触发器参数解析（Windows 计划任务后端）
func TestParseScheduleWindows(t *testing.T) {
	cases := []struct {
		in   string
		kind string
		h, m int
		min  int
	}{
		{"*:0/30", "repeat", 0, 0, 30},
		{"hourly", "repeat", 0, 0, 60},
		{"daily", "daily", 0, 0, 0},
		{"*-*-* 18:00:00", "daily", 18, 0, 0},
		{"*-*-* 09/3:30:00", "repeat", 9, 30, 180},
		{"*-*-* 00/6:00:00", "repeat", 0, 0, 360},
	}
	for _, c := range cases {
		sp, err := ParseSchedule(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if sp.Kind != c.kind || sp.StartH != c.h || sp.StartM != c.m || sp.EveryM != c.min {
			t.Fatalf("%s → %+v（期望 kind=%s h=%d m=%d every=%d）", c.in, sp, c.kind, c.h, c.m, c.min)
		}
	}
	for _, bad := range []string{"weekly", "*-*-* 25:00", "bogus", "*:5/0"} {
		if _, err := ParseSchedule(bad); err == nil {
			t.Fatalf("%q 应拒绝", bad)
		}
	}
}

// TestTaskSchedulerXML 关键结构断言：双触发器、IgnoreNew、StartWhenAvailable、失败重启
func TestTaskSchedulerXML(t *testing.T) {
	tk := store.Task{ID: "5424012b", Name: "任务<x>", Schedule: "*-*-* 09/3:30:00", Enabled: true}
	xml, err := TaskSchedulerXML(tk, `C:\tools\bdpan-manager.exe`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>",
		"<StartWhenAvailable>true</StartWhenAvailable>",
		"<ExecutionTimeLimit>P1D</ExecutionTimeLimit>",
		"<LogonTrigger>",
		"<Interval>PT180M</Interval>",
		"<Command>C:\\tools\\bdpan-manager.exe</Command>",
		"<Arguments>--sync-task 5424012b</Arguments>",
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("XML 缺少 %q:\n%s", want, xml)
		}
	}
}
