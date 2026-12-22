// Package app 是 wxdl 的核心流程：参数 -> 解析 -> 下载 -> 校验 -> 落盘 -> 退出码。
// 命令行和批量模式共用它，批量模式直接调用同一份逻辑。
package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"wxdl/internal/auth"
	"wxdl/internal/media"
	"wxdl/internal/netutil"
	"wxdl/internal/resolve"
)

const (
	ExitOK           = 0
	ExitError        = 1
	ExitNoLogin      = 2
	ExitLoginExpired = 3
	ExitNoVideo      = 4
	ExitLowDisk      = 5
	ExitUsage        = 2 // 用法错误码
)

type Options struct {
	Out          string
	CookieFile   string
	MetaOnly     bool
	MaxMB        int
	Cookie       string // 批量模式/交互模式可预先载入，避免每条重复读盘
	CookieSource string
	Progress     func(downloaded, total int64) // 可选，视频下载进度
	// 仅包围真正的视频下载阶段（不含解析/封面/校验后的收尾），
	// 供上层启停进度动画；为空则不启用。
	OnDownloadStart func()
	OnDownloadEnd   func()
}

type Loggers struct {
	Info func(string)
	Err  func(string)
}

func DefaultLoggers() Loggers {
	return Loggers{
		Info: func(s string) { fmt.Println("[wxdl] " + s) },
		Err:  func(s string) { fmt.Fprintln(os.Stderr, "[wxdl] error: "+s) },
	}
}

func WriteMeta(outDir string, meta map[string]any) (string, error) {
	path := filepath.Join(outDir, "meta.json")
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(meta); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(out, in)
	if e := out.Close(); cerr == nil {
		cerr = e
	}
	if cerr != nil {
		return cerr
	}
	return os.Remove(src)
}

// Result 是一次下载的结果，供交互式界面展示落盘路径。
type Result struct {
	ExitCode  int
	OutDir    string
	VideoPath string
}

// RunWithResult 处理一条链接并返回结构化结果。
func RunWithResult(link string, opt Options, lg Loggers) Result {
	res := Result{}
	ret := func(code int) Result {
		res.ExitCode = code
		return res
	}
	if opt.MaxMB <= 0 {
		lg.Err("--max-mb / WXDL_MAX_MB must be > 0")
		return ret(ExitError)
	}
	maxBytes := int64(opt.MaxMB) * 1024 * 1024

	cookie, cookieSource := "", ""
	if !opt.MetaOnly {
		if opt.Cookie != "" {
			cookie, cookieSource = opt.Cookie, opt.CookieSource
		} else {
			cookie, cookieSource = auth.LoadCookie(opt.CookieFile)
		}
		if cookieSource == "" {
			cookieSource = auth.CookieFile(opt.CookieFile)
		}
	}

	client := netutil.NewClient(resolve.HTTPTimeout, false)
	if id, err := resolve.ParseShareID(link); err == nil {
		lg.Info("resolving " + resolve.ShareURL(id))
	}

	var loginProblem, videoProblem string
	result, err := resolve.Resolve(client, link, cookie)
	if err != nil {
		if resolve.IsKind(err, resolve.ErrLoginExpired) {
			loginProblem = fmt.Sprintf("%s (cookie: %s)", err, cookieSource)
		} else if resolve.IsKind(err, resolve.ErrVideoUnavailable) {
			videoProblem = err.Error()
		} else {
			lg.Err("resolve: " + err.Error())
			return ret(ExitError)
		}
		result, err = resolve.Resolve(client, link, "")
		if err != nil {
			lg.Err("resolve: " + err.Error())
			return ret(ExitError)
		}
	}

	meta := result.Meta
	outDir := filepath.Join(opt.Out, result.ShortID)
	res.OutDir = outDir
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		lg.Err("mkdir: " + err.Error())
		return ret(ExitError)
	}

	tmpDir, err := os.MkdirTemp("", "wxdl_"+result.ShortID+"_")
	if err != nil {
		lg.Err("temp dir: " + err.Error())
		return ret(ExitError)
	}
	defer os.RemoveAll(tmpDir)

	// 下载不设整体时限：200 MiB 文件在慢网下不该因为总耗时被切断，
	// 建连与响应头仍分别受 30s / 60s 限制。
	dlClient := netutil.NewClient(0, false)
	failed := false
	if result.CoverURL != "" {
		tmpCover := filepath.Join(tmpDir, "cover.jpg")
		_, err = media.Download(dlClient, result.CoverURL, tmpCover, maxBytes)
		if err == nil {
			var w, h int
			w, h, err = media.InspectCover(tmpCover)
			if err == nil {
				meta["cover"] = map[string]any{"width": w, "height": h}
				err = moveFile(tmpCover, filepath.Join(outDir, "cover.jpg"))
				if err == nil {
					meta["cover_file"] = "cover.jpg"
				}
			}
		}
		if err != nil {
			failed = true
		}
	}
	if !failed && result.VideoURL != "" {
		func() {
			if opt.OnDownloadStart != nil {
				opt.OnDownloadStart()
			}
			if opt.OnDownloadEnd != nil {
				defer opt.OnDownloadEnd()
			}
			tmpVideo := filepath.Join(tmpDir, "video.mp4")
			var size int64
			var progressArgs []func(int64, int64)
			if opt.Progress != nil {
				progressArgs = append(progressArgs, opt.Progress)
			}
			size, err = media.Download(dlClient, result.VideoURL, tmpVideo, maxBytes, progressArgs...)
			if err == nil {
				var info media.VideoInfo
				info, err = media.InspectVideo(tmpVideo)
				if err == nil {
					videoName := VideoFileName(meta)
					videoPath := filepath.Join(outDir, videoName)
					err = moveFile(tmpVideo, videoPath)
					if err == nil {
						summary := media.Summarize(info)
						summary["size_bytes"] = size
						if d, ok := summary["duration"].(float64); ok {
							meta["duration"] = d
						}
						meta["video_file"] = videoName
						meta["video"] = summary
						res.VideoPath = videoPath
						lg.Info(fmt.Sprintf("saved %s (%vs, %vx%v, %.1f MiB)",
							videoPath, summary["duration"], summary["width"], summary["height"],
							float64(size)/1048576))
					}
				}
			}
			if err != nil {
				failed = true
			}
		}()
	}
	if err != nil || failed {
		if _, e := WriteMeta(outDir, meta); e != nil {
			lg.Err("write meta.json: " + e.Error())
		}
		if err != nil {
			lg.Err("download/verify: " + err.Error())
		}
		return ret(ExitError)
	}

	metaPath, err := WriteMeta(outDir, meta)
	if err != nil {
		lg.Err("write meta.json: " + err.Error())
		return ret(ExitError)
	}
	lg.Info("meta -> " + metaPath)

	if meta["video_file"] != nil || opt.MetaOnly {
		return ret(ExitOK)
	}
	// 程序自身文案保持英文；notice 来自接口返回，原样透传，不参与「终端文案英文化」。
	notice := ""
	if s, ok := meta["notice"].(string); ok && s != "" {
		notice = "; notice: " + s
	}
	lg.Info("see " + metaPath + " for details")
	if loginProblem != "" {
		lg.Err(fmt.Sprintf("%s. meta+cover only%s. (exit %d)", loginProblem, notice, ExitLoginExpired))
		return ret(ExitLoginExpired)
	}
	if videoProblem != "" {
		lg.Err(fmt.Sprintf("%s. meta+cover only%s. (exit %d)", videoProblem, notice, ExitNoVideo))
		return ret(ExitNoVideo)
	}
	lg.Err(fmt.Sprintf("no cookie (%s), meta+cover only. Run 'wxdl login'. (exit %d)",
		cookieSource, ExitNoLogin))
	return ret(ExitNoLogin)
}

// Run 处理一条链接，返回退出码（批量模式与常规命令行用）。
func Run(link string, opt Options, lg Loggers) int {
	return RunWithResult(link, opt, lg).ExitCode
}
