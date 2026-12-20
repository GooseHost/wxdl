// Package resolve 把一条视频号分享链接解析成元数据 + 视频地址。
// 只用标准库、只做网络请求、不读写磁盘，可被命令行之外的程序复用。
//
// 原理（两步）：
//  1. 视频号公开预览页可匿名取到文案、作者、发布时间、互动数和封面，但不给视频地址。
//  2. 元宝网页端支持解析视频号分享链接：带自己的登录态换一个临时访问凭据，
//     再用凭据向预览页同一个接口请求，就能得到可直接播放的视频地址。
//
package resolve

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wxdl/internal/auth"
	"wxdl/internal/netutil"
)

// 接口地址用变量而非常量：默认值就是正式地址，但调用方（或端到端测试）
// 可以整体覆盖成自建代理 / 本地 mock，便于复用解析逻辑。
var (
	PreviewHost     = "https://channels.weixin.qq.com"
	PreviewFeedAPI  = PreviewHost + "/finder-preview/api/feed/get_feed_info"
	YuanbaoHost     = "https://yuanbao.tencent.com"
	YuanbaoParseAPI = YuanbaoHost + "/api/weixin/get_parse_result"
)

const (
	UserAgent   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	HTTPTimeout = 120 * time.Second
)

// 元宝侧表示「未登录 / 会话过期」的业务错误码
var authErrorCodes = map[string]bool{"20000": true, "401": true, "1001": true, "20036": true}

type Kind int

const (
	ErrGeneric Kind = iota
	ErrInvalidLink
	ErrLoginExpired
	ErrVideoUnavailable
)

type Error struct {
	Kind    Kind
	Message string
}

func (e *Error) Error() string { return e.Message }

func newErr(k Kind, format string, a ...interface{}) error {
	return &Error{Kind: k, Message: fmt.Sprintf(format, a...)}
}

// Result 是解析结果；Meta 可直接写成 meta.json。
type Result struct {
	ShortID  string
	ShareURL string
	Meta     map[string]any
	VideoURL string // 有时效，拿到后尽快下载
	CoverURL string
}

var (
	reShare   = regexp.MustCompile(`weixin\.qq\.com/sph/([A-Za-z0-9_-]+)`)
	rePreview = regexp.MustCompile(`channels\.weixin\.qq\.com/finder-preview/pages/sph\?[^#\s]*?\bid=([A-Za-z0-9_-]+)`)
	reID      = regexp.MustCompile(`[?&]id=([A-Za-z0-9_-]+)`)
	reBare    = regexp.MustCompile(`^[A-Za-z0-9_-]{6,32}$`)
	reHTTP    = regexp.MustCompile(`https?://[^\s]+`)
	reLoc     = regexp.MustCompile(`(?:/sph/|[?&]id=)([A-Za-z0-9_-]+)`)
	reBr      = regexp.MustCompile(`(?i)<br\s*/?>`)
	reTag     = regexp.MustCompile(`<[^>]+>`)
	reSpace   = regexp.MustCompile(`\s+`)
)

// ParseShareID 从短链、预览页链接、一段分享文字或裸短码里取出短码。
func ParseShareID(text string) (string, error) {
	text = strings.TrimSpace(text)
	for _, re := range []*regexp.Regexp{reShare, rePreview, reID} {
		if m := re.FindStringSubmatch(text); m != nil {
			return m[1], nil
		}
	}
	if reBare.MatchString(text) {
		return text, nil
	}
	if m := reHTTP.FindString(text); m != "" {
		client := netutil.NewClient(HTTPTimeout, true)
		req, err := http.NewRequest(http.MethodGet, m, nil)
		if err == nil {
			req.Header.Set("User-Agent", UserAgent)
			resp, err := client.Do(req)
			if err == nil {
				loc := resp.Header.Get("Location")
				resp.Body.Close()
				if m2 := reLoc.FindStringSubmatch(loc); m2 != nil {
					return m2[1], nil
				}
			}
		}
	}
	return "", newErr(ErrInvalidLink, "no share ID in %q", text)
}

func ShareURL(shortID string) string { return "https://weixin.qq.com/sph/" + shortID }

// ParseCount 把 "255"、"1.2万"、"10万+" 这类展示数字转成整数；转不了就原样返回。
func ParseCount(v any) any {
	if v == nil {
		return 0
	}
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return int(i)
		}
	}
	s := strings.TrimRight(strings.TrimSpace(asString(v)), "+")
	if s == "" {
		return 0
	}
	mult := 1.0
	if strings.HasSuffix(s, "万") {
		mult, s = 1e4, s[:len(s)-len("万")]
	} else if strings.HasSuffix(s, "亿") {
		mult, s = 1e8, s[:len(s)-len("亿")]
	}
	s = strings.ReplaceAll(s, ",", "")
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return int(math.Round(f * mult))
	}
	if i, err := strconv.Atoi(s); err == nil {
		return i
	}
	return v
}

func StripHTML(v any) string {
	if v == nil {
		return ""
	}
	s := reBr.ReplaceAllString(asString(v), " ")
	s = reTag.ReplaceAllString(s, "")
	return strings.TrimSpace(reSpace.ReplaceAllString(html.UnescapeString(s), " "))
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func asSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func asString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	case int:
		return float64(x), true
	}
	return 0, false
}

func postJSON(client *http.Client, urlStr string, payload any, headers map[string]string) (map[string]any, *http.Response, error) {
	return netutil.PostJSON(client, urlStr, payload, headers)
}

// FetchPublicFeed 匿名请求公开预览页数据接口，返回原始 JSON（不含视频地址）。
func FetchPublicFeed(client *http.Client, shortID string) (map[string]any, *http.Response, error) {
	headers := map[string]string{
		"Content-Type": "application/json",
		"Accept":       "application/json, text/plain, */*",
		"User-Agent":   UserAgent,
		"Origin":       PreviewHost,
		"Referer":      fmt.Sprintf("%s/finder-preview/pages/sph?id=%s", PreviewHost, shortID),
	}
	return postJSON(client, PreviewFeedAPI,
		map[string]any{"baseReq": map[string]any{"generalToken": ""}, "shortUri": shortID}, headers)
}

// BuildMeta 把公开预览数据整理成稳定的元数据结构。
func BuildMeta(shortID string, publicFeed map[string]any) map[string]any {
	data := asMap(publicFeed["data"])
	feed := asMap(data["feedInfo"])
	author := asMap(data["authorInfo"])
	errObj := asMap(data["errMsg"])
	ct, _ := asFloat(feed["createtime"])
	var iso any
	if ct > 0 {
		iso = time.Unix(int64(ct), 0).In(time.FixedZone("CST", 8*3600)).Format(time.RFC3339)
	}
	pics := asSlice(feed["picInfo"])
	notice := StripHTML(errObj["title"])
	meta := map[string]any{
		"id":              shortID,
		"share_url":       ShareURL(shortID),
		"description":     feed["description"],
		"author":          author["nickname"],
		"create_time":     feed["createtime"],
		"create_time_iso": iso,
		"interactions": map[string]any{
			"like":    ParseCount(feed["likeCountFmt"]),
			"fav":     ParseCount(feed["favCountFmt"]),
			"forward": ParseCount(feed["forwardCountFmt"]),
			"comment": ParseCount(feed["commentCountFmt"]),
		},
		"pic_count":  len(pics),
		"duration":   nil,
		"cover_file": nil,
		"video_file": nil,
		"video":      nil,
		"notice":     nil,
	}
	if notice != "" {
		meta["notice"] = notice
	}
	return meta
}

func extractVideoURL(feedInfo map[string]any) string {
	for _, field := range []string{"h264VideoInfo", "h265VideoInfo"} {
		if u := asString(asMap(feedInfo[field])["videoUrl"]); u != "" {
			return u
		}
	}
	return asString(feedInfo["videoUrl"])
}

func randomHex(n int) string {
	b := make([]byte, (n+1)/2)
	if _, err := rand.Read(b); err != nil {
		return strings.Repeat("0", n)
	}
	return hex.EncodeToString(b)[:n]
}

// FetchVideoURL 带元宝登录态换取临时凭据，再向预览接口请求，返回可直接播放的视频地址。
func FetchVideoURL(client *http.Client, shareURL, cookie string) (string, error) {
	if lacking := auth.MissingFields(cookie); len(lacking) > 0 {
		return "", newErr(ErrLoginExpired, "cookie missing %s", strings.Join(lacking, "、"))
	}
	cmap := auth.ParseCookie(cookie)
	headers := map[string]string{
		"Accept":           "application/json, text/plain, */*",
		"Accept-Language":  "zh-CN,zh;q=0.9,en;q=0.8",
		"Content-Type":     "application/json",
		"Origin":           YuanbaoHost,
		"Referer":          YuanbaoHost + "/",
		"User-Agent":       UserAgent,
		"X-Requested-With": "XMLHttpRequest",
		"X-Source":         "web",
		"X-Platform":       "mac",
		"X-Language":       "zh-CN",
		"X-Id":             cmap["hy_user"],
		"T-Userid":         cmap["hy_user"],
		"Cookie":           strings.TrimSpace(cookie),
	}
	parsed, resp, err := postJSON(client, YuanbaoParseAPI,
		map[string]any{"type": "video_channel_url", "url": shareURL, "scene": 1}, headers)
	if resp != nil && (resp.StatusCode == 401 || resp.StatusCode == 403) {
		return "", newErr(ErrLoginExpired, "cookie expired (HTTP %d)", resp.StatusCode)
	}
	if err != nil {
		return "", err
	}
	errCode := asString(asMap(parsed["error"])["code"])
	if errCode == "" {
		errCode = asString(parsed["code"])
	}
	if authErrorCodes[errCode] {
		return "", newErr(ErrLoginExpired, "cookie expired (code %s)", errCode)
	}
	data := asMap(parsed["data"])
	playable := asString(data["playable_url"])
	exportID := asString(data["wx_export_id"])
	token := ""
	if playable != "" {
		if u, err := url.Parse(playable); err == nil {
			q := u.Query()
			token = q.Get("token")
			if eid := q.Get("eid"); eid != "" {
				exportID = eid
			}
		}
	}
	if exportID == "" || token == "" {
		return "", newErr(ErrVideoUnavailable,
			"no temp token (code=%s, msg=%s)",
			asString(parsed["code"]), asString(parsed["msg"]))
	}

	rid := fmt.Sprintf("%x-%s", time.Now().Unix(), randomHex(8))
	page := PreviewHost + "/finder-preview/pages/feed"
	pageURL := strings.ReplaceAll(url.QueryEscape(page), "%3A", ":")
	apiURL := fmt.Sprintf("%s?_rid=%s&_pageUrl=%s", PreviewFeedAPI, rid, pageURL)
	referer := fmt.Sprintf("%s?entry_card_type=48&comment_scene=39&appid=0&token=%s&entry_scene=0&eid=%s",
		page, url.QueryEscape(token), url.QueryEscape(exportID))
	feedResp, _, err := postJSON(client, apiURL,
		map[string]any{"baseReq": map[string]any{"generalToken": token}, "exportId": exportID},
		map[string]string{
			"Accept":          "application/json, text/plain, */*",
			"Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8",
			"Content-Type":    "application/json",
			"Origin":          PreviewHost,
			"Referer":         referer,
			"User-Agent":      UserAgent,
		})
	if err != nil {
		return "", err
	}
	if asString(feedResp["errCode"]) != "0" {
		return "", newErr(ErrGeneric, "preview API error: code=%s %s", asString(feedResp["errCode"]), asString(feedResp["errMsg"]))
	}
	data2 := asMap(feedResp["data"])
	err2 := asMap(data2["errMsg"])
	if errMsgIndicatesFailure(err2) {
		// 有些内容只给 errMsg.type、不给文字，此时把原始结构一并带出，便于定位
		// 是「已删除 / 权限限制 / 仅图文」还是临时凭据不被接受。
		reason := strings.TrimSpace(strings.Join([]string{
			"type=" + asString(err2["type"]),
			StripHTML(err2["title"]),
			StripHTML(err2["content"]),
		}, " "))
		raw, _ := json.Marshal(err2)
		topMsg := asString(feedResp["errMsg"])
		return "", newErr(ErrVideoUnavailable, "video unavailable: %s (errMsg=%s, top=%s)",
			reason, clip(string(raw), 300), clip(topMsg, 120))
	}
	videoURL := extractVideoURL(asMap(data2["feedInfo"]))
	if videoURL == "" {
		keys := make([]string, 0, len(data2))
		for k := range data2 {
			keys = append(keys, k)
		}
		return "", newErr(ErrVideoUnavailable, "no video URL (image post? data keys: %s)",
			strings.Join(keys, ","))
	}
	return videoURL, nil
}

// Resolve 一步到位：链接 -> Result。cookie 为空时只返回公开元数据。
func Resolve(client *http.Client, link, cookie string) (Result, error) {
	shortID, err := ParseShareID(link)
	if err != nil {
		return Result{}, err
	}
	shareURL := ShareURL(shortID)
	publicFeed, resp, err := FetchPublicFeed(client, shortID)
	if resp != nil && resp.StatusCode >= 400 {
		return Result{}, newErr(ErrGeneric, "public feed HTTP %d", resp.StatusCode)
	}
	if err != nil {
		return Result{}, newErr(ErrGeneric, "public feed: %v", err)
	}
	if asString(publicFeed["errCode"]) != "0" {
		return Result{}, newErr(ErrGeneric, "public feed error: code=%s %s",
			asString(publicFeed["errCode"]), asString(publicFeed["errMsg"]))
	}
	meta := BuildMeta(shortID, publicFeed)
	feed := asMap(asMap(publicFeed["data"])["feedInfo"])
	coverURL := asString(feed["coverUrl"])
	if coverURL == "" {
		for _, p := range asSlice(feed["picInfo"]) {
			if u := asString(asMap(p)["url"]); u != "" {
				coverURL = u
				break
			}
		}
	}
	result := Result{ShortID: shortID, ShareURL: shareURL, Meta: meta, CoverURL: coverURL}
	if cookie != "" {
		result.VideoURL, err = FetchVideoURL(client, shareURL, cookie)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

// errMsgIndicatesFailure 判断预览接口是否真的报错：
// type 是数字码，0 表示「无错误」，不能因为字段存在就当成失败；
// title / content 去 HTML 后非空，或 type 为非零/不可解析的值，才算真的不可播放。
func errMsgIndicatesFailure(err2 map[string]any) bool {
	if StripHTML(err2["title"]) != "" || StripHTML(err2["content"]) != "" {
		return true
	}
	v, ok := err2["type"]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case uint64:
		return x != 0
	case string:
		if x == "" {
			return false
		}
		if f, err := strconv.ParseFloat(x, 64); err == nil {
			return f != 0
		}
		return true
	case bool:
		return x
	default:
		return true
	}
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// IsKind 判断错误类型，供命令行决定退出码。
func IsKind(err error, k Kind) bool {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind == k
	}
	return false
}
