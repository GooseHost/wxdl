package main

import (
	"bytes"
	"strings"
	"testing"

	"wxdl/internal/progress"
)

func testDisplay() (*cliDisplay, *bytes.Buffer, *bytes.Buffer) {
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	return &cliDisplay{out: out, errOut: errOut, sp: progress.New(out, false)}, out, errOut
}

func TestDisplayBuffersLogsUntilFinish(t *testing.T) {
	d, out, errOut := testDisplay()
	lg := d.Loggers()
	lg.Info("outside")
	if !strings.Contains(out.String(), "[wxdl] outside") {
		t.Fatal("未开启动画时日志应立即输出")
	}
	d.Start()
	lg.Info("resolving x")
	lg.Err("bad thing")
	if strings.Contains(out.String(), "resolving x") || strings.Contains(errOut.String(), "bad thing") {
		t.Fatal("动画期间日志应被缓冲")
	}
	d.On(1048576, -1)
	d.Finish()
	if !strings.Contains(out.String(), "[wxdl] resolving x") || !strings.Contains(errOut.String(), "[wxdl] error: bad thing") {
		t.Fatalf("结束后应 flush:\nout=%q\nerr=%q", out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "> downloading... / 1.0 MiB") || !strings.Contains(out.String(), "> downloading... done") {
		t.Fatalf("缺少进度: %q", out.String())
	}
	if strings.Contains(errOut.String(), "resolving x") || strings.Contains(out.String(), "bad thing") {
		t.Fatal("Info/Err 写串了目标")
	}
}

func TestDisplayReusablePerItem(t *testing.T) {
	d, out, errOut := testDisplay()
	lg := d.Loggers()
	for i := 0; i < 2; i++ {
		d.Start()
		lg.Info("round")
		d.On(1048576, -1)
		d.Finish()
	}
	if n := strings.Count(out.String(), "[wxdl] round"); n != 2 {
		t.Fatalf("每轮日志都应 flush: %d\n%s", n, out.String())
	}
	if n := strings.Count(out.String(), "> downloading... done"); n != 2 {
		t.Fatalf("应有两轮动画: %d\n%s", n, out.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("不该有错误输出: %q", errOut.String())
	}
}

func TestIsTTY(t *testing.T) {
	if isTTY(&bytes.Buffer{}) {
		t.Fatal("内存 writer 不应算终端")
	}
}
