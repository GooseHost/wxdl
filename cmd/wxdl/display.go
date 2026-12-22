package main

import (
	"fmt"
	"io"
	"os"

	"wxdl/internal/app"
	"wxdl/internal/progress"
)

// cliDisplay 让命令行与批量模式也显示进度动画。
// 动画期间把程序日志攒起来，结束时一次打印，避免与回车刷新互相穿插。
type cliDisplay struct {
	out     io.Writer
	errOut  io.Writer
	sp      *progress.Spinner
	active  bool
	pending []logLine
}

type logLine struct {
	isErr bool
	text  string
}

func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func newCLIDisplay() *cliDisplay {
	return &cliDisplay{
		out: os.Stdout, errOut: os.Stderr,
		sp: progress.New(os.Stdout, isTTY(os.Stdout)),
	}
}

// On 直接作为 app.Options.Progress 的回调。
func (d *cliDisplay) On(got, size int64) { d.sp.On(got, size) }

func (d *cliDisplay) Start() {
	if d.active {
		return
	}
	d.active = true
	d.sp.Start()
}

func (d *cliDisplay) Finish() {
	if !d.active {
		return
	}
	d.sp.Finish()
	d.active = false
	for _, l := range d.pending {
		d.emit(l)
	}
	d.pending = nil
}

func (d *cliDisplay) Loggers() app.Loggers {
	return app.Loggers{
		Info: func(s string) { d.log(false, "[wxdl] "+s) },
		Err:  func(s string) { d.log(true, "[wxdl] error: "+s) },
	}
}

func (d *cliDisplay) log(isErr bool, line string) {
	l := logLine{isErr: isErr, text: line}
	if d.active {
		d.pending = append(d.pending, l)
		return
	}
	d.emit(l)
}

func (d *cliDisplay) emit(l logLine) {
	w := d.out
	if l.isErr {
		w = d.errOut
	}
	fmt.Fprintln(w, l.text)
}
