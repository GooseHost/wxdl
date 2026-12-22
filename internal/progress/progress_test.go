package progress

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestSpinnerTerminalFrames(t *testing.T) {
	var buf bytes.Buffer
	sp := New(&buf, true)
	sp.Start()
	sp.On(2*1048576, 4*1048576)
	time.Sleep(650 * time.Millisecond) // 至少跨过 4 帧（120ms/帧 + 启动余量）
	sp.Finish()
	s := buf.String()
	if !strings.Contains(s, "\r") || !strings.Contains(s, "> downloading... done") {
		t.Fatalf("终端模式应有回车动画和结束行: %q", s)
	}
	if !strings.Contains(s, "2.0 MiB / 4.0 MiB") {
		t.Fatalf("缺少下载量/总量: %q", s)
	}
	for _, f := range []string{"/", "-", "\\", "|"} {
		if !strings.Contains(s, "> downloading... "+f) {
			t.Fatalf("缺少帧 %q: %q", f, s)
		}
	}
}

func TestSpinnerPlainOutput(t *testing.T) {
	var buf bytes.Buffer
	sp := New(&buf, false)
	sp.Start()
	sp.On(0, -1)
	sp.On(1048576, 3*1048576)
	sp.On(3*1048576, 3*1048576)
	sp.Finish()
	s := buf.String()
	if strings.Contains(s, "\r") {
		t.Fatalf("非终端模式不应写回车: %q", s)
	}
	for _, want := range []string{"> downloading... / 0.0 MiB", "> downloading... - 1.0 MiB / 3.0 MiB", "> downloading... \\ 3.0 MiB / 3.0 MiB", "> downloading... done"} {
		if !strings.Contains(s, want) {
			t.Fatalf("缺少 %q:\n%s", want, s)
		}
	}
	if n := strings.Count(s, "> downloading... - 1.0 MiB / 3.0 MiB"); n != 1 {
		t.Fatalf("同一 MiB 不应重复打印: %d", n)
	}
}

func TestSpinnerReusable(t *testing.T) {
	var buf bytes.Buffer
	sp := New(&buf, false)
	for i := 0; i < 3; i++ {
		sp.Start()
		sp.Start() // 重复 Start 应被忽略
		sp.On(1048576, -1)
		sp.Finish()
		sp.Finish() // 重复 Finish 应被忽略
	}
	if n := strings.Count(buf.String(), "> downloading... done"); n != 3 {
		t.Fatalf("批量复用应恰好 3 轮: %d\n%s", n, buf.String())
	}
	if n := strings.Count(buf.String(), "> downloading... / 1.0 MiB"); n != 3 {
		t.Fatalf("每轮进度与帧序应重置: %d\n%s", n, buf.String())
	}
}
