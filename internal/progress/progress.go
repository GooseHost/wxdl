// Package progress 提供下载进度与 /-\| 动画，交互、命令行和批量模式共用。
// 只依赖标准库；非终端输出改用逐行文本，不写回车控制符。
package progress

import (
	"fmt"
	"io"
	"sync/atomic"
	"time"
)

// Spinner 用原子变量接收下载字节数，按固定节奏刷新一行进度。
// 同一个 Spinner 可以反复 Start/Finish（批量模式每条链接各一轮）。
type Spinner struct {
	out        io.Writer
	tty        bool
	downloaded int64
	total      int64
	lastLine   int64 // 非终端模式下上次已打印的 MiB 整值
	frameIdx   int64 // 非终端模式下每次打印轮换一帧
	stop       chan struct{}
	done       chan struct{}
	running    bool
}

func New(out io.Writer, tty bool) *Spinner {
	return &Spinner{out: out, tty: tty, lastLine: -1}
}

// On 直接作为 app.Options.Progress 的回调。
func (s *Spinner) On(got, size int64) {
	atomic.StoreInt64(&s.downloaded, got)
	atomic.StoreInt64(&s.total, size)
	if !s.tty {
		s.printPlain(got, size)
	}
}

func (s *Spinner) line(frame byte, got, size int64) string {
	txt := fmt.Sprintf("> downloading... %c %.1f MiB", frame, float64(got)/1048576)
	if size > 0 {
		txt += fmt.Sprintf(" / %.1f MiB", float64(size)/1048576)
	}
	return txt
}

// printPlain 每增长 1 MiB 打一行纯文本，供管道、重定向和日志收集使用。
func (s *Spinner) printPlain(got, size int64) {
	mib := got / 1048576
	if mib <= atomic.LoadInt64(&s.lastLine) {
		return
	}
	atomic.StoreInt64(&s.lastLine, mib)
	frames := []byte{'/', '-', '\\', '|'}
	i := atomic.AddInt64(&s.frameIdx, 1) - 1
	fmt.Fprintln(s.out, s.line(frames[i%int64(len(frames))], got, size))
}

func (s *Spinner) Start() {
	if s.running {
		return
	}
	s.running = true
	atomic.StoreInt64(&s.downloaded, 0)
	atomic.StoreInt64(&s.total, 0)
	atomic.StoreInt64(&s.lastLine, -1)
	atomic.StoreInt64(&s.frameIdx, 0)
	if !s.tty {
		return
	}
	s.stop = make(chan struct{})
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		frames := []byte{'/', '-', '\\', '|'}
		i := 0
		t := time.NewTicker(120 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				fmt.Fprint(s.out, "\r"+s.line(frames[i%len(frames)],
					atomic.LoadInt64(&s.downloaded), atomic.LoadInt64(&s.total))+"   ")
				i++
			}
		}
	}()
}

func (s *Spinner) Finish() {
	if !s.running {
		return
	}
	if s.tty {
		close(s.stop)
		<-s.done
		fmt.Fprint(s.out, "\r> downloading... done                                        \n")
	} else {
		fmt.Fprintln(s.out, "> downloading... done")
	}
	s.running = false
}
