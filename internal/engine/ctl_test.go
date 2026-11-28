package engine

import "testing"

// TestCtlAppendDrainRoundtrip JSONL 追加 + rename 排干：多进程追加不互相覆盖，
// 排干后队列清空，排干期间的新写入落到下一轮。
func TestCtlAppendDrainRoundtrip(t *testing.T) {
	dir := t.TempDir()
	if err := AppendCtl(dir, "t1",
		CtlOp{Op: CtlRefresh},
		CtlOp{Op: CtlPrioritize, Paths: []string{"a.txt"}}); err != nil {
		t.Fatal(err)
	}
	AppendCtl(dir, "t1", CtlOp{Op: CtlPause}) // 第二次追加：旧实现会覆盖，JSONL 应保留
	ops := DrainCtl(dir, "t1")
	if len(ops) != 3 || ops[0].Op != CtlRefresh || ops[1].Op != CtlPrioritize || ops[2].Op != CtlPause {
		t.Fatalf("应按序取到 3 条指令: %+v", ops)
	}
	if again := DrainCtl(dir, "t1"); len(again) != 0 {
		t.Fatalf("排干后应为空: %+v", again)
	}
	if err := AppendCtl(dir, "t1", CtlOp{Op: CtlResume}); err != nil {
		t.Fatal(err)
	}
	if ops := DrainCtl(dir, "t1"); len(ops) != 1 || ops[0].Op != CtlResume {
		t.Fatalf("排干期间的新指令应完整保留: %+v", ops)
	}
}
