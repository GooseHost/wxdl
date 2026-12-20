// Package repl 提供不带参数运行 wxdl 时的交互式界面：引导登录，然后循环下载。
// 只依赖标准库；在提示处输入 q 回车退出（不做单键 ESC 捕获，那需要终端 raw mode）。
package repl

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"wxdl/internal/app"
	"wxdl/internal/auth"
	"wxdl/internal/update"
)

// Deps 把外部依赖收在一起，方便测试时注入假的下载/登录实现。
type Deps struct {
	LoadCookie func() (string, string)
	SaveCookie func(value, path string) (string, error)
	// Download 返回 (退出码, 视频落盘路径, 本轮日志)
	// 日志单独返回，等进度动画结束后再一次性打印，避免屏幕交错。
	Download func(link string, opt app.Options) (int, string, string)
	// CheckUpdate 无更新或失败时返回 false，调用方不打印任何东西。
	CheckUpdate    func() (update.Info, bool)
	DownloadUpdate func(update.Info) (string, bool)
	DefaultOut     string
	MaxMB          int
}

// Run 用标准输入输出启动交互界面，返回进程退出码。
func Run() int {
	return run(os.Stdin, os.Stdout, defaultDeps(os.Stdout))
}

func defaultDeps(out io.Writer) Deps {
	maxMB := 200
	if n, err := strconv.Atoi(auth.Env("WXDL_MAX_MB")); err == nil && n > 0 {
		maxMB = n
	}
	return Deps{
		LoadCookie: func() (string, string) { return auth.LoadCookie("") },
		SaveCookie: auth.SaveCookie,
		Download: func(link string, opt app.Options) (int, string, string) {
			var logs bytes.Buffer
			r := app.RunWithResult(link, opt, loggers(&logs))
			return r.ExitCode, r.VideoPath, logs.String()
		},
		CheckUpdate:    update.Check,
		DownloadUpdate: update.Download,
		DefaultOut:     "out",
		MaxMB:          maxMB,
	}
}

func loggers(out io.Writer) app.Loggers {
	return app.Loggers{
		Info: func(s string) { fmt.Fprintln(out, s) },
		Err:  func(s string) { fmt.Fprintln(out, s) },
	}
}

func prompt(sc *bufio.Scanner, out io.Writer, text string, echo bool) (string, bool) {
	fmt.Fprint(out, "> "+text)
	if !sc.Scan() {
		fmt.Fprintln(out)
		return "", false
	}
	line := strings.TrimSpace(sc.Text())
	// 非终端（管道/重定向/测试）输入不会回显换行，这里补上，避免提示挤成一行。
	if echo {
		fmt.Fprintln(out)
	}
	return line, true
}

func isTerminal(in io.Reader) bool {
	if f, ok := in.(*os.File); ok {
		st, err := f.Stat()
		return err == nil && st.Mode()&os.ModeCharDevice != 0
	}
	return false
}

// isQuit 只认单独一个 q（大小写不限），其余输入一律当作普通内容继续。
func isQuit(s string) bool {
	return strings.EqualFold(strings.TrimSpace(s), "q")
}

type spinner struct {
	out        io.Writer
	downloaded *int64
	total      *int64
	stop       chan struct{}
	done       chan struct{}
}

func (s *spinner) start() {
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
				got := float64(atomic.LoadInt64(s.downloaded)) / 1048576
				line := fmt.Sprintf("\r> downloading... %c %.1f MiB", frames[i%len(frames)], got)
				if total := atomic.LoadInt64(s.total); total > 0 {
					line = fmt.Sprintf("%s / %.1f MiB", line, float64(total)/1048576)
				}
				fmt.Fprint(s.out, line+"   ")
				i++
			}
		}
	}()
}

func (s *spinner) finish() {
	close(s.stop)
	<-s.done
	fmt.Fprint(s.out, "\r> downloading... done                                        \n")
}

// offerUpdate 只在确有新版且当前平台有对应资产时询问；查询失败/无更新完全静默。
// 返回值表示用户是否借此退出（输入 q）。
func offerUpdate(sc *bufio.Scanner, out io.Writer, d Deps, echo bool) bool {
	if d.CheckUpdate == nil || d.DownloadUpdate == nil {
		return false
	}
	info, ok := d.CheckUpdate()
	if !ok {
		return false
	}
	ans, ok := prompt(sc, out, update.PromptText(info), echo)
	if !ok {
		return true
	}
	return update.HandleAnswer(ans, out, info, d.DownloadUpdate)
}

func run(in io.Reader, out io.Writer, d Deps) int {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	echo := !isTerminal(in)

	fmt.Fprintln(out, "> welcome wxdl please login")

	if offerUpdate(sc, out, d, echo) {
		fmt.Fprintln(out, "> bye")
		return app.ExitOK
	}

	cookie, source := d.LoadCookie()
	if cookie != "" && len(auth.MissingFields(cookie)) == 0 {
		fmt.Fprintf(out, "> already logged in (%s), skip login\n", source)
	} else {
		user, ok := prompt(sc, out, "copy 'hy_user' here : ", echo)
		if !ok || isQuit(user) {
			return app.ExitOK
		}
		token, ok := prompt(sc, out, "copy 'hy_token' here : ", echo)
		if !ok || isQuit(token) {
			return app.ExitOK
		}
		if user == "" || token == "" {
			fmt.Fprintln(out, "> login failed: hy_user and hy_token can not be empty")
			return app.ExitError
		}
		cookie = "hy_user=" + user + "; hy_token=" + token + "; hy_source=web"
		path, err := d.SaveCookie(cookie, "")
		if err != nil {
			fmt.Fprintln(out, "> login failed: "+err.Error())
			return app.ExitError
		}
		source = path
		fmt.Fprintln(out, "> login successfully")
	}
	fmt.Fprintln(out, "> you can download video now")

	maxMB := d.MaxMB
	if maxMB <= 0 {
		maxMB = 200
	}
	defaultOut := d.DefaultOut
	if defaultOut == "" {
		defaultOut = "out"
	}

	for {
		link, ok := prompt(sc, out, "Enter the video URL : ", echo)
		if !ok || isQuit(link) {
			break
		}
		if link == "" {
			continue
		}
		dir, ok := prompt(sc, out, fmt.Sprintf("where do you want to download? (Default is %s) : ", defaultOut), echo)
		if !ok || isQuit(dir) {
			break
		}
		if dir == "" {
			dir = defaultOut
		}

		var downloaded, total int64
		sp := &spinner{out: out, downloaded: &downloaded, total: &total, stop: make(chan struct{}), done: make(chan struct{})}
		sp.start()
		opt := app.Options{
			Out:          dir,
			MaxMB:        maxMB,
			Cookie:       cookie,
			CookieSource: source,
			Progress: func(got, size int64) {
				atomic.StoreInt64(&downloaded, got)
				atomic.StoreInt64(&total, size)
			},
		}
		rc, videoPath, logs := d.Download(link, opt)
		sp.finish()
		if logs != "" {
			fmt.Fprint(out, logs)
		}

		if rc != app.ExitOK || videoPath == "" {
			fmt.Fprintf(out, "> download failed (exit code %d)\n", rc)
			if rc == app.ExitLoginExpired {
				fmt.Fprintln(out, "> login expired, please restart wxdl and login again")
			}
		} else {
			abs, err := filepath.Abs(videoPath)
			if err != nil {
				abs = videoPath
			}
			fmt.Fprintln(out, "> download successfully !")
			fmt.Fprintln(out, "> here is your video : "+abs)
		}
		fmt.Fprintln(out, "> enter q to exit wxdl")
		again, ok := prompt(sc, out, "", echo)
		if !ok || isQuit(again) {
			break
		}
	}
	fmt.Fprintln(out, "> bye")
	return app.ExitOK
}
