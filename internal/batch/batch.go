// Package batch 提供串行限速批量下载，直接调用 app.Run，不 fork 外部进程。
package batch

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"wxdl/internal/app"
	"wxdl/internal/auth"
)

type Options struct {
	Out       string
	MinGap    int
	MaxGap    int
	PerMin    int
	MinFreeMB int64
	Base      app.Options // 透传给每条链接的参数
	// 每条链接开始/结束的钩子，供上层启停进度动画；为空则不启用。
	OnItemStart func()
	OnItemEnd   func()
}

var (
	reShareLink = regexp.MustCompile(`weixin\.qq\.com/sph/([A-Za-z0-9_-]+)`)
	reBatchID   = regexp.MustCompile(`[?&]id=([A-Za-z0-9_-]+)`)
	reBatchBare = regexp.MustCompile(`^[A-Za-z0-9_-]{6,32}$`)
)

func shortID(s string) string {
	if m := reShareLink.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	if m := reBatchID.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	if reBatchBare.MatchString(s) {
		return s
	}
	return ""
}

func readLinks(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	seen := make(map[string]bool)
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimSuffix(sc.Text(), "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key := shortID(line)
		if key == "" {
			key = line
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, line)
	}
	return out, sc.Err()
}

// Run 返回退出码：0 全成功、1 有失败、3 登录态失效、5 磁盘不足、2 用法错误。
func Run(listPath string, opt Options, lg app.Loggers) int {
	if opt.MinGap < 0 || opt.MaxGap < opt.MinGap || opt.PerMin < 1 {
		lg.Err("bad gap/limit")
		return app.ExitUsage
	}
	links, err := readLinks(listPath)
	if err != nil {
		lg.Err("read list: " + err.Error())
		return app.ExitUsage
	}
	if len(links) == 0 {
		lg.Info("empty list")
		return app.ExitOK
	}
	if err := os.MkdirAll(opt.Out, 0o755); err != nil {
		lg.Err("mkdir: " + err.Error())
		return app.ExitUsage
	}
	tsv := filepath.Join(opt.Out, "batch.tsv")
	if _, err := os.Stat(tsv); os.IsNotExist(err) {
		if err := os.WriteFile(tsv, []byte("time\tid\trc\tseconds\tlink\n"), 0o644); err != nil {
			lg.Err("write batch.tsv: " + err.Error())
			return app.ExitUsage
		}
	}

	say := func(s string) { lg.Info("[batch " + time.Now().Format("15:04:05") + "] " + s) }
	say(fmt.Sprintf("%d links -> %s, gap %d-%ds, max %d/min",
		len(links), opt.Out, opt.MinGap, opt.MaxGap, opt.PerMin))

	// 登录态只加载一次，批量里每条复用，避免重复读盘
	base := opt.Base
	base.Out = opt.Out
	if !base.MetaOnly && base.Cookie == "" {
		base.Cookie, base.CookieSource = auth.LoadCookie(base.CookieFile)
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	var starts []int64
	ok, skip, fail, ran, finalRC := 0, 0, 0, 0, 0
	var failedLinks []string

	for i, link := range links {
		n := i + 1
		id := shortID(link)
		if id != "" {
			if name := downloadedVideo(filepath.Join(opt.Out, id)); name != "" {
				say(fmt.Sprintf("[%d/%d] skip %s (%s exists)", n, len(links), id, name))
				skip++
				continue
			}
		}
		if free := freeMB(opt.Out); free >= 0 && free < opt.MinFreeMB {
			say(fmt.Sprintf("low disk: %dMB < %dMB, stop. %d left.", free, opt.MinFreeMB, len(links)-i))
			finalRC = app.ExitLowDisk
			break
		}
		if ran > 0 && opt.MaxGap > 0 {
			gap := opt.MinGap + rng.Intn(opt.MaxGap-opt.MinGap+1)
			if gap > 0 {
				say(fmt.Sprintf("wait %ds", gap))
				time.Sleep(time.Duration(gap) * time.Second)
			}
		}
		if len(starts) >= opt.PerMin {
			oldest := starts[len(starts)-opt.PerMin]
			wait := oldest + 60 - time.Now().Unix()
			if wait > 0 {
				say(fmt.Sprintf("rate limit: wait %ds (max %d/min)", wait, opt.PerMin))
				time.Sleep(time.Duration(wait) * time.Second)
			}
		}
		t0 := time.Now()
		starts = append(starts, t0.Unix())
		ran++
		name := id
		if name == "" {
			name = link
		}
		say(fmt.Sprintf("[%d/%d] start %s", n, len(links), name))
		if opt.OnItemStart != nil {
			opt.OnItemStart()
		}
		rc := app.Run(link, base, lg)
		if opt.OnItemEnd != nil {
			opt.OnItemEnd()
		}
		secs := int64(time.Since(t0).Seconds())
		rec := fmt.Sprintf("%s\t%s\t%d\t%d\t%s\n",
			time.Now().Format("2006-01-02T15:04:05-0700"), blankDash(id), rc, secs, link)
		if f, err := os.OpenFile(tsv, os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			f.WriteString(rec)
			f.Close()
		}
		switch rc {
		case app.ExitOK:
			ok++
			say(fmt.Sprintf("[%d/%d] done %s (%ds)", n, len(links), name, secs))
		case app.ExitLoginExpired:
			fail++
			failedLinks = append(failedLinks, link)
			say(fmt.Sprintf("[%d/%d] cookie expired (exit 3), stop. Re-login and rerun to resume. %d left.",
				n, len(links), len(links)-n))
			finalRC = app.ExitLoginExpired
		default:
			fail++
			failedLinks = append(failedLinks, link)
			say(fmt.Sprintf("[%d/%d] fail %s (exit %d), next", n, len(links), name, rc))
		}
		if finalRC != 0 {
			break
		}
	}
	say(fmt.Sprintf("done: ok %d, skip %d, fail %d, total %d. log %s", ok, skip, fail, len(links), tsv))
	if len(failedLinks) > 0 {
		say("failed:")
		for _, l := range failedLinks {
			say("  " + l)
		}
	}
	if finalRC != 0 {
		return finalRC
	}
	if fail > 0 {
		return 1
	}
	return 0
}

// downloadedVideo 返回该条已落盘的视频文件名；没有则返回空串。
// 先看 meta.json 记录的 video_file，再兼容旧的 video.mp4，最后兜底扫描 .mp4。
func downloadedVideo(dir string) string {
	if b, err := os.ReadFile(filepath.Join(dir, "meta.json")); err == nil {
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			if name, ok := m["video_file"].(string); ok && name != "" {
				name = filepath.Base(name)
				if st, err := os.Stat(filepath.Join(dir, name)); err == nil && st.Size() > 0 {
					return name
				}
			}
		}
	}
	if st, err := os.Stat(filepath.Join(dir, "video.mp4")); err == nil && st.Size() > 0 {
		return "video.mp4"
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".mp4") {
			continue
		}
		if st, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && st.Size() > 0 {
			return e.Name()
		}
	}
	return ""
}

func blankDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
