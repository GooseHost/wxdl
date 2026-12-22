package app

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wxdl/internal/progress"
	"wxdl/internal/resolve"
)

// ---- 造一个结构完整的 MP4（标准库构造）----

func mp4box(typ string, payload []byte) []byte {
	b := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(b[:4], uint32(len(b)))
	copy(b[4:8], typ)
	copy(b[8:], payload)
	return b
}

func mp4cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func mp4u32(v uint32) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, v)
	return b
}

func stsd(video bool) []byte {
	var entry []byte
	if video {
		p := make([]byte, 78)
		binary.BigEndian.PutUint16(p[24:26], 640)
		binary.BigEndian.PutUint16(p[26:28], 360)
		entry = mp4box("avc1", p)
	} else {
		entry = mp4box("mp4a", append(make([]byte, 28),
			mp4box("esds", []byte{0, 0, 0, 0, 0x05, 0x02, 0x12, 0x10})...))
	}
	return mp4box("stsd", mp4cat(make([]byte, 4), mp4u32(1), entry))
}

func stbl(video bool, sizes []uint32, chunkOff uint32) []byte {
	x := make([]byte, 12+4*len(sizes))
	copy(x[8:12], mp4u32(uint32(len(sizes))))
	for i, s := range sizes {
		copy(x[12+i*4:], mp4u32(s))
	}
	parts := [][]byte{
		stsd(video),
		mp4box("stsz", x),
		mp4box("stsc", mp4cat(make([]byte, 4), mp4u32(1), mp4u32(1), mp4u32(uint32(len(sizes))), mp4u32(1))),
		mp4box("stco", mp4cat(make([]byte, 4), mp4u32(1), mp4u32(chunkOff))),
	}
	if video {
		parts = append(parts, mp4box("stss", mp4cat(make([]byte, 4), mp4u32(1), mp4u32(1))))
	}
	return mp4box("stbl", mp4cat(parts...))
}

func trak(video bool, sizes []uint32, chunkOff uint32) []byte {
	h := "soun"
	if video {
		h = "vide"
	}
	hdlr := mp4box("hdlr", append(make([]byte, 8), []byte(h)...))
	mdhd := mp4box("mdhd", mp4cat(make([]byte, 12), mp4u32(1000), mp4u32(3000)))
	return mp4box("trak", mp4box("mdia", mp4cat(mdhd, hdlr, mp4box("minf", stbl(video, sizes, chunkOff)))))
}

func sampleMP4() []byte {
	ftyp := mp4box("ftyp", []byte("isom0000isom"))
	vSizes := []uint32{100, 200, 150}
	aSizes := []uint32{40, 60}
	build := func(vOff, aOff uint32) []byte {
		mvhd := mp4box("mvhd", mp4cat(make([]byte, 12), mp4u32(1000), mp4u32(3000)))
		moov := mp4box("moov", mp4cat(mvhd, trak(true, vSizes, vOff), trak(false, aSizes, aOff)))
		return mp4cat(ftyp, moov, mp4box("mdat", make([]byte, 1024)))
	}
	first := build(0, 0)
	// 第一次构造只为算出 mdat 数据区的绝对偏移；stco 是定长字段，长度不变。
	moov := first[len(ftyp) : len(first)-1024-8]
	mdatData := uint32(len(ftyp) + len(moov) + 8)
	return build(mdatData, mdatData+450)
}

func sampleJPEG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 24, 12))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

// TestEndToEnd 用本地 mock 完整跑一遍：解析 -> 取临时凭据 -> 下载封面/视频 -> 校验 -> 落盘。
func TestEndToEnd(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/cover.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(sampleJPEG())
		case r.URL.Path == "/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			w.Write(sampleMP4())
		case r.URL.Path == "/api/weixin/get_parse_result":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{},
				"data": map[string]any{
					"playable_url": srv.URL + "/play?token=TK123&eid=EID456",
					"wx_export_id": "EID456",
				},
			})
		case r.URL.Path == "/finder-preview/api/feed/get_feed_info":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			base := asMapForTest(body["baseReq"])
			tok, _ := base["generalToken"].(string)
			if tok != "" {
				json.NewEncoder(w).Encode(map[string]any{
					"errCode": 0,
					"data": map[string]any{
						"feedInfo": map[string]any{
							"h264VideoInfo": map[string]any{"videoUrl": srv.URL + "/video.mp4"},
						},
					},
				})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{
				"errCode": 0,
				"data": map[string]any{
					"feedInfo": map[string]any{
						"description": "测试标题", "createtime": 1700000000,
						"likeCountFmt": "1.2万", "favCountFmt": "3",
						"forwardCountFmt": "10万+", "commentCountFmt": "5",
						"coverUrl": srv.URL + "/cover.jpg",
						"picInfo":  []any{map[string]any{"url": srv.URL + "/cover.jpg"}},
					},
					"authorInfo": map[string]any{"nickname": "测试作者"},
					"errMsg":     map[string]any{},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 覆盖接口地址到 mock（resolve 里的地址是可覆盖变量）
	old := []string{resolve.PreviewHost, resolve.PreviewFeedAPI, resolve.YuanbaoHost, resolve.YuanbaoParseAPI}
	resolve.PreviewHost = srv.URL
	resolve.PreviewFeedAPI = srv.URL + "/finder-preview/api/feed/get_feed_info"
	resolve.YuanbaoHost = srv.URL
	resolve.YuanbaoParseAPI = srv.URL + "/api/weixin/get_parse_result"
	defer func() {
		resolve.PreviewHost, resolve.PreviewFeedAPI = old[0], old[1]
		resolve.YuanbaoHost, resolve.YuanbaoParseAPI = old[2], old[3]
	}()

	outRoot := t.TempDir()
	lg := Loggers{Info: func(string) {}, Err: func(s string) { t.Log("err:", s) }}
	opt := Options{
		Out: outRoot, MaxMB: 10,
		Cookie: "hy_user=u; hy_token=t", CookieSource: "测试注入",
	}
	rc := Run("https://weixin.qq.com/sph/AbCd1234", opt, lg)
	if rc != ExitOK {
		t.Fatalf("退出码 = %d，期望 0", rc)
	}
	dir := filepath.Join(outRoot, "AbCd1234")
	for _, f := range []string{"meta.json", "cover.jpg", "测试标题——测试作者.mp4"} {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.Size() == 0 {
			t.Fatalf("产物缺失或为空: %s (%v)", f, err)
		}
	}
	var meta map[string]any
	b, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	if meta["id"] != "AbCd1234" || meta["author"] != "测试作者" || meta["video_file"] != "测试标题——测试作者.mp4" {
		t.Fatalf("meta 不对: %s", b)
	}
	if meta["cover_file"] != "cover.jpg" || meta["cover"] == nil {
		t.Fatalf("封面信息缺失: %s", b)
	}
	v := asMapForTest(meta["video"])
	if v["video_codec"] != "h264" || v["audio_codec"] != "aac" || v["width"] != float64(640) {
		t.Fatalf("video 段不对: %v", v)
	}
	inter := asMapForTest(meta["interactions"])
	if inter["like"] != float64(12000) {
		t.Fatalf("互动数解析不对: %v", inter)
	}
	// 纯净下载：不应产出任何加工文件，meta 里也不该有加工字段
	for _, f := range []string{"frames", "transcript.txt"} {
		if _, err := os.Stat(filepath.Join(dir, f)); !os.IsNotExist(err) {
			t.Fatalf("不该产出加工文件: %s", f)
		}
	}
	for _, k := range []string{"transcript", "transcript_file", "verified_samples"} {
		if _, ok := meta[k]; ok {
			t.Fatalf("meta 里仍有加工字段 %s", k)
		}
	}
	// meta.json 里绝不能出现 Cookie 的值
	if strings.Contains(string(b), "hy_token=t") || strings.Contains(string(b), "TK123") {
		t.Fatal("meta.json 泄露了登录态或临时凭据")
	}
}

func asMapForTest(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// TestEndToEndNoLogin 验证没有登录态时仍保存公开元数据与封面，且退出码为 2。
func TestEndToEndNoLogin(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cover.jpg":
			w.Write(sampleJPEG())
		case "/finder-preview/api/feed/get_feed_info":
			json.NewEncoder(w).Encode(map[string]any{
				"errCode": 0,
				"data": map[string]any{
					"feedInfo":   map[string]any{"description": "公开内容", "coverUrl": srv.URL + "/cover.jpg"},
					"authorInfo": map[string]any{"nickname": "作者"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldHost, oldAPI := resolve.PreviewHost, resolve.PreviewFeedAPI
	resolve.PreviewHost, resolve.PreviewFeedAPI = srv.URL, srv.URL+"/finder-preview/api/feed/get_feed_info"
	defer func() { resolve.PreviewHost, resolve.PreviewFeedAPI = oldHost, oldAPI }()

	root := t.TempDir()
	lg := Loggers{Info: func(string) {}, Err: func(string) {}}
	rc := Run("AbCd5678", Options{Out: root, MaxMB: 10, CookieSource: "无"}, lg)
	if rc != ExitNoLogin {
		t.Fatalf("退出码 = %d，期望 2", rc)
	}
	dir := filepath.Join(root, "AbCd5678")
	if _, err := os.Stat(filepath.Join(dir, "meta.json")); err != nil {
		t.Fatal("应保存 meta.json")
	}
	if _, err := os.Stat(filepath.Join(dir, "cover.jpg")); err != nil {
		t.Fatal("应保存封面")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.EqualFold(filepath.Ext(e.Name()), ".mp4") {
			t.Fatalf("不该有视频文件: %s", e.Name())
		}
	}
}

// TestEndToEndRealDownload 用真实 MP4 走完整下载链路，并挂上进度回调与
// 下载阶段钩子：验证帧字符、字节数、自动命名、meta 与 Result 一致，
// 以及动画只在下载阶段启停（解析/封面/校验不在其中）。
func TestEndToEndRealDownload(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/cover.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(sampleJPEG())
		case r.URL.Path == "/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Length", fmt.Sprint(len(sampleMP4())))
			w.Write(sampleMP4())
		case r.URL.Path == "/api/weixin/get_parse_result":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{},
				"data": map[string]any{
					"playable_url": srv.URL + "/play?token=TK123&eid=EID456",
					"wx_export_id": "EID456",
				},
			})
		case r.URL.Path == "/finder-preview/api/feed/get_feed_info":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			if tok, _ := asMapForTest(body["baseReq"])["generalToken"].(string); tok != "" {
				json.NewEncoder(w).Encode(map[string]any{
					"errCode": 0,
					"data": map[string]any{
						"feedInfo": map[string]any{
							"h264VideoInfo": map[string]any{"videoUrl": srv.URL + "/video.mp4"},
						},
					},
				})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{
				"errCode": 0,
				"data": map[string]any{
					"feedInfo": map[string]any{
						"description": "<b>测试标题</b><br>换行", "createtime": 1700000000,
						"coverUrl": srv.URL + "/cover.jpg",
					},
					"authorInfo": map[string]any{"nickname": "测试作者"},
					"errMsg":     map[string]any{},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	old := []string{resolve.PreviewHost, resolve.PreviewFeedAPI, resolve.YuanbaoHost, resolve.YuanbaoParseAPI}
	resolve.PreviewHost = srv.URL
	resolve.PreviewFeedAPI = srv.URL + "/finder-preview/api/feed/get_feed_info"
	resolve.YuanbaoHost = srv.URL
	resolve.YuanbaoParseAPI = srv.URL + "/api/weixin/get_parse_result"
	defer func() {
		resolve.PreviewHost, resolve.PreviewFeedAPI = old[0], old[1]
		resolve.YuanbaoHost, resolve.YuanbaoParseAPI = old[2], old[3]
	}()

	outRoot := t.TempDir()
	var logs []string
	lg := Loggers{
		Info: func(s string) { logs = append(logs, "info: "+s) },
		Err:  func(s string) { logs = append(logs, "err: "+s) },
	}
	var progBuf bytes.Buffer
	sp := progress.New(&progBuf, false)
	var events []string
	var lastGot, lastTotal int64
	opt := Options{
		Out: outRoot, MaxMB: 10,
		Cookie: "hy_user=u; hy_token=t", CookieSource: "测试注入",
		Progress: func(got, size int64) {
			lastGot, lastTotal = got, size
			sp.On(got, size)
		},
		OnDownloadStart: func() { events = append(events, "start"); sp.Start() },
		OnDownloadEnd:   func() { events = append(events, "end"); sp.Finish() },
	}
	res := RunWithResult("https://weixin.qq.com/sph/AbCd1234", opt, lg)
	if res.ExitCode != ExitOK {
		t.Fatalf("退出码 = %d，日志: %v", res.ExitCode, logs)
	}

	// 进度回调真被下载触发，且拿到 Content-Length
	if lastGot <= 0 || lastTotal != lastGot {
		t.Fatalf("进度未触发或总量不对: got=%d total=%d", lastGot, lastTotal)
	}
	p := progBuf.String()
	if !strings.Contains(p, "> downloading... / ") || !strings.Contains(p, "MiB") || !strings.Contains(p, "> downloading... done") {
		t.Fatalf("缺少真实进度输出: %q", p)
	}

	// 钩子精确包围下载阶段，且各一次
	if strings.Join(events, ",") != "start,end" {
		t.Fatalf("下载阶段钩子不对: %v", events)
	}
	// 解析日志应排在 start 之前（动画未覆盖解析阶段）
	joined := strings.Join(logs, "\n")
	if i := strings.Index(joined, "resolving "); i < 0 || i > strings.Index(joined, "saved ") {
		t.Fatalf("日志顺序异常: %s", joined)
	}

	wantName := "测试标题 换行——测试作者.mp4"
	dir := filepath.Join(outRoot, "AbCd1234")
	st, err := os.Stat(filepath.Join(dir, wantName))
	if err != nil || st.Size() == 0 {
		t.Fatalf("命名产物缺失: %s (%v)", wantName, err)
	}
	if res.VideoPath != filepath.Join(dir, wantName) {
		t.Fatalf("VideoPath = %q", res.VideoPath)
	}
	if _, err := os.Stat(filepath.Join(dir, "video.mp4")); !os.IsNotExist(err) {
		t.Fatal("不该再有 video.mp4")
	}
	b, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	if meta["video_file"] != wantName {
		t.Fatalf("meta video_file = %v, want %q", meta["video_file"], wantName)
	}
	if v := asMapForTest(meta["video"]); v["size_bytes"] != float64(lastGot) {
		t.Fatalf("meta size_bytes = %v, want %d", v["size_bytes"], lastGot)
	}
}

// TestEndToEndNoVideoKeepsSpinnerSilent 验证拿不到视频时不会谎报 downloading... done。
func TestEndToEndNoVideoKeepsSpinnerSilent(t *testing.T) {
	var progBuf bytes.Buffer
	sp := progress.New(&progBuf, false)
	sp.Start()
	sp.Finish()
	if progBuf.Len() != 0 {
		t.Fatalf("没有真实下载时不应输出任何进度: %q", progBuf.String())
	}
}
