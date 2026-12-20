// Package media 负责限大小的流式下载与本地校验。
// 全部用 Go 标准库：JPEG 用 image/jpeg 解码配置校验，MP4 用内部 mp4 包解析，
// 不调用任何外部命令。
package media

import (
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"strconv"

	"wxdl/internal/mp4"
	"wxdl/internal/resolve"
)

const DefaultMaxMB = 200

// VideoInfo 是解析出的容器信息，让上层不必直接依赖 mp4 包。
type VideoInfo = mp4.Info

type SizeLimitExceededError struct{ Message string }

func (e *SizeLimitExceededError) Error() string { return e.Message }

type MediaError struct{ Message string }

func (e *MediaError) Error() string { return e.Message }

// Download 流式下载到 dst，超过 maxBytes 立刻中止并删除半成品，返回字节数。
// onProgress 可选：每读到一块就回调 (已下载字节, 总字节；未知为 -1)。
func Download(client *http.Client, urlStr, dst string, maxBytes int64, onProgress ...func(downloaded, total int64)) (total int64, err error) {
	var progress func(int64, int64)
	if len(onProgress) > 0 {
		progress = onProgress[0]
	}
	req, err := http.NewRequest(http.MethodGet, urlStr, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", resolve.UserAgent)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Referer", resolve.PreviewHost+"/")

	defer func() {
		if err != nil {
			os.Remove(dst)
		}
	}()

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	contentLen := int64(-1)
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if n, e := strconv.ParseInt(cl, 10, 64); e == nil {
			if n > maxBytes {
				return 0, &SizeLimitExceededError{fmt.Sprintf("%.1f MiB > limit %.0f MiB",
					float64(n)/1048576, float64(maxBytes)/1048576)}
			}
			contentLen = n
		}
	}
	f, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	for {
		n, e := resp.Body.Read(buf)
		if n > 0 {
			total += int64(n)
			if total > maxBytes {
				return total, &SizeLimitExceededError{fmt.Sprintf("over limit %.0f MiB, aborted", float64(maxBytes)/1048576)}
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				return total, werr
			}
			if progress != nil {
				progress(total, contentLen)
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return total, e
		}
	}
	return total, nil
}

// InspectCover 用标准库解码器确认是张能读的图，并返回宽高。
func InspectCover(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0, &MediaError{fmt.Sprintf("bad cover: %v", err)}
	}
	_ = format
	return cfg.Width, cfg.Height, nil
}

// InspectVideo 解析 MP4 并做结构校验，确认下载到的文件可读。
func InspectVideo(path string) (VideoInfo, error) {
	info, err := mp4.Inspect(path)
	if err != nil {
		return info, &MediaError{fmt.Sprintf("bad video: %v", err)}
	}
	if err := mp4.Verify(info); err != nil {
		return info, &MediaError{fmt.Sprintf("verify failed: %v", err)}
	}
	return info, nil
}

// Summarize 整理成 meta.json 里的 video 字段。
func Summarize(info VideoInfo) map[string]any {
	var dur any
	if info.Duration > 0 {
		dur = float64(int64(info.Duration*1000+0.5)) / 1000
	}
	var width, height any
	if info.Width > 0 {
		width = info.Width
	}
	if info.Height > 0 {
		height = info.Height
	}
	var videoCodec, audioCodec any
	if info.VideoCodec != "" {
		videoCodec = info.VideoCodec
	}
	if info.AudioCodec != "" {
		audioCodec = info.AudioCodec
	}
	return map[string]any{
		"container":      info.Format,
		"brand":          info.Brand,
		"duration":       dur,
		"width":          width,
		"height":         height,
		"video_codec":    videoCodec,
		"audio_codec":    audioCodec,
		"video_samples":  info.VideoSamples,
		"audio_samples":  info.AudioSamples,
		"sync_samples":   len(info.SyncSamples),
		"fragmented_mp4": info.Fragmented,
	}
}

func IsSizeLimit(err error) bool {
	var e *SizeLimitExceededError
	return errors.As(err, &e)
}
