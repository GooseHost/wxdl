// wxdl：把一条视频号分享链接保存到本地。单文件，只依赖 Go 标准库。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"wxdl/internal/app"
	"wxdl/internal/auth"
	"wxdl/internal/batch"
	"wxdl/internal/repl"
	"wxdl/internal/update"
)

func usage() {
	fmt.Fprintln(os.Stderr, `wxdl - download WeChat Channels video

Usage:
  wxdl                              interactive shell
  wxdl <link or ID> [flags]         download one (or: wxdl get <link> [flags])
  wxdl batch <links.txt> [flags]    throttled batch, resumable
  wxdl login [--cookie STRING]      import Yuanbao web cookie
  wxdl auth-check                   check cookie file
  wxdl --new                        check for a new release
  wxdl version                      version

Flags:
  --out DIR              output root (default ./out)
  --cookie-file PATH     cookie file (default ~/.config/wxdl/yuanbao.cookie)
  --meta-only            public metadata + cover only
  --max-mb N             max size in MiB (default 200)

Batch:
  --min-gap N --max-gap N   random wait in seconds (default 5-10)
  --per-min N               max starts per minute (default 6)
  --min-free-mb N           min free disk MiB (default 300)
  --                        pass remaining flags to each download

Exit: 0 ok; 1 input/network/file error; 2 no cookie; 3 cookie expired;
      4 no video; 5 low disk (batch only).`)
}

func envInt(key string, def int) (int, error) {
	s := auth.Env(key)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return n, nil
}

func commonFlags(fs *flag.FlagSet, opt *app.Options, defMB int) {
	fs.StringVar(&opt.Out, "out", "out", "output dir")
	fs.StringVar(&opt.CookieFile, "cookie-file", "", "cookie file")
	fs.BoolVar(&opt.MetaOnly, "meta-only", false, "metadata + cover only")
	fs.IntVar(&opt.MaxMB, "max-mb", defMB, "max size in MiB")
}

func takeLink(args []string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	needsValue := map[string]bool{
		"--out": true, "-out": true, "--cookie-file": true, "-cookie-file": true,
		"--max-mb": true, "-max-mb": true,
		"--min-gap": true, "--max-gap": true, "--per-min": true, "--min-free-mb": true,
		"--cookie": true,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if needsValue[a] {
			i++
			continue
		}
		if strings.Contains(a, "=") && strings.HasPrefix(a, "-") {
			continue
		}
		if !strings.HasPrefix(a, "-") {
			rest := append([]string{}, args[:i]...)
			rest = append(rest, args[i+1:]...)
			return a, rest
		}
	}
	return "", args
}

func defaultMaxMB(lg app.Loggers) (int, bool) {
	n, err := envInt("WXDL_MAX_MB", 200)
	if err != nil {
		lg.Err(err.Error())
		return 0, false
	}
	return n, true
}

func cmdGet(args []string, d *cliDisplay) int {
	lg := d.Loggers()
	defMB, ok := defaultMaxMB(lg)
	if !ok {
		return app.ExitError
	}
	link, rest := takeLink(args)
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var opt app.Options
	commonFlags(fs, &opt, defMB)
	if err := fs.Parse(rest); err != nil {
		return app.ExitUsage
	}
	if link == "" {
		link = firstArg(fs.Args())
	}
	if link == "" {
		usage()
		return app.ExitUsage
	}
	if !opt.MetaOnly {
		opt.Progress = d.On
		opt.OnDownloadStart, opt.OnDownloadEnd = d.Start, d.Finish
	}
	return app.Run(link, opt, lg)
}

func firstArg(a []string) string {
	if len(a) > 0 {
		return a[0]
	}
	return ""
}

func cmdBatch(args []string, d *cliDisplay) int {
	lg := d.Loggers()
	defMB, ok := defaultMaxMB(lg)
	if !ok {
		return app.ExitError
	}
	var extra []string
	if i := indexOf(args, "--"); i >= 0 {
		extra = args[i+1:]
		args = args[:i]
	}
	listPath, rest := takeLink(args)
	rest = append(rest, extra...)
	fs := flag.NewFlagSet("batch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var opt batch.Options
	var base app.Options
	commonFlags(fs, &base, defMB)
	minGap, _ := envInt("WXDL_BATCH_MIN_GAP", 5)
	maxGap, _ := envInt("WXDL_BATCH_MAX_GAP", 10)
	perMin, _ := envInt("WXDL_BATCH_PER_MIN", 6)
	freeMB, _ := envInt("WXDL_BATCH_MIN_FREE_MB", 300)
	fs.IntVar(&opt.MinGap, "min-gap", minGap, "min gap (s)")
	fs.IntVar(&opt.MaxGap, "max-gap", maxGap, "max gap (s)")
	fs.IntVar(&opt.PerMin, "per-min", perMin, "max starts per minute")
	fs.Int64Var(&opt.MinFreeMB, "min-free-mb", int64(freeMB), "min free MiB")
	if err := fs.Parse(rest); err != nil {
		return app.ExitUsage
	}
	if listPath == "" {
		listPath = firstArg(fs.Args())
	}
	if listPath == "" {
		usage()
		return app.ExitUsage
	}
	if _, err := os.Stat(listPath); err != nil {
		lg.Err("list not found: " + listPath)
		return app.ExitUsage
	}
	opt.Base = base
	if !base.MetaOnly {
		opt.Base.Progress = d.On
		opt.Base.OnDownloadStart, opt.Base.OnDownloadEnd = d.Start, d.Finish
	}
	if opt.Out == "" {
		opt.Out = base.Out
	}
	return batch.Run(listPath, opt, lg)
}

func indexOf(a []string, s string) int {
	for i, v := range a {
		if v == s {
			return i
		}
	}
	return -1
}

func cmdLogin(args []string, lg app.Loggers) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var cookie, path string
	fs.StringVar(&cookie, "cookie", "", "cookie string (stdin if empty)")
	fs.StringVar(&path, "cookie-file", "", "save path")
	if err := fs.Parse(args); err != nil {
		return app.ExitUsage
	}
	if cookie == "" {
		fmt.Fprintln(os.Stderr, "paste cookie (hy_user + hy_token), Ctrl-D to end:")
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			lg.Err("read stdin: " + err.Error())
			return app.ExitError
		}
		cookie = string(b)
	}
	out, err := auth.SaveCookie(cookie, path)
	if err != nil {
		lg.Err(err.Error())
		return app.ExitError
	}
	saved, err := os.ReadFile(out)
	n := 0
	if err == nil {
		n = len(auth.ParseCookie(string(saved)))
	}
	lg.Info(fmt.Sprintf("cookie saved %s (%d fields)", out, n))
	return app.ExitOK
}

func cmdAuthCheck(args []string, lg app.Loggers) int {
	fs := flag.NewFlagSet("auth-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var path string
	fs.StringVar(&path, "cookie-file", "", "cookie file")
	if err := fs.Parse(args); err != nil {
		return app.ExitUsage
	}
	cookie, src := auth.LoadCookie(path)
	if cookie == "" {
		lg.Err("no cookie: " + src)
		return app.ExitNoLogin
	}
	if lacking := auth.MissingFields(cookie); len(lacking) > 0 {
		lg.Err("cookie missing " + strings.Join(lacking, ",") + ": " + src)
		return app.ExitLoginExpired
	}
	lg.Info("cookie OK: " + src)
	return app.ExitOK
}

// cmdNew 手动查一次新版。沿用自动检查的静默规则：查询失败不打印任何东西；
// 确认已是最新时给一行反馈，避免手动敲命令后毫无回音。
func cmdNew() int {
	info, ok, upToDate := update.CheckDetailed()
	if !ok {
		if upToDate {
			fmt.Println("> wxdl " + update.Version + " is up to date")
		}
		return app.ExitOK
	}
	fmt.Print("> " + update.PromptText(info))
	sc := bufio.NewScanner(os.Stdin)
	if !sc.Scan() {
		fmt.Println()
		return app.ExitOK
	}
	ans := strings.TrimSpace(sc.Text())
	if st, err := os.Stdin.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
		fmt.Println()
	}
	update.HandleAnswer(ans, os.Stdout, info, update.Download)
	return app.ExitOK
}

func main() {
	ensureConsoleWidth(desiredConsoleCols())
	printBanner()
	lg := app.DefaultLoggers()
	d := newCLIDisplay()
	args := os.Args[1:]
	if len(args) == 0 {
		os.Exit(repl.Run())
	}
	var rc int
	switch args[0] {
	case "get", "save":
		rc = cmdGet(args[1:], d)
	case "batch":
		rc = cmdBatch(args[1:], d)
	case "login":
		rc = cmdLogin(args[1:], lg)
	case "auth-check":
		rc = cmdAuthCheck(args[1:], lg)
	case "version", "--version", "-v":
		fmt.Println(update.DisplayVersion())
		rc = app.ExitOK
	case "--new", "new":
		rc = cmdNew()
	case "help", "-h", "--help":
		usage()
		rc = app.ExitOK
	default:
		rc = cmdGet(args, d)
	}
	os.Exit(rc)
}
