package update

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type fakeTransport struct {
	status int
	body   string
	err    error
}

func (f fakeTransport) RoundTrip(*http.Request) (*http.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &http.Response{
		StatusCode: f.status,
		Body:       io.NopCloser(strings.NewReader(f.body)),
		Header:     make(http.Header),
	}, nil
}

func clientWith(f fakeTransport) *http.Client {
	return &http.Client{Transport: f}
}

// withVersion 让测试模拟 workflow 注入的版本号；默认 Version 是 dev。
func withVersion(t *testing.T, v string) {
	t.Helper()
	old := Version
	Version = v
	t.Cleanup(func() { Version = old })
}

func TestNewer(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v0.2.0", "0.1.0", true},
		{"0.2.0", "0.1.0", true},
		{"v1.0.0", "0.9.9", true},
		{"v0.1.1", "0.1.0", true},
		{"v0.1.0", "0.1.0", false},
		{"v0.1.0", "0.2.0", false},
		{"0.2.0-beta", "0.1.0", false},
		{"garbage", "0.1.0", false},
		{"v0.2.0", "", false},
	}
	for _, c := range cases {
		if got := Newer(c.latest, c.current); got != c.want {
			t.Fatalf("Newer(%q,%q)=%v want %v", c.latest, c.current, got, c.want)
		}
	}
}

func TestAssetName(t *testing.T) {
	want := "wxdl-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		want += ".exe"
	}
	if got := AssetName(); got != want {
		t.Fatalf("AssetName=%q want %q", got, want)
	}
}

func TestCheckSuccess(t *testing.T) {
	withVersion(t, "0.1.1")
	asset := AssetName()
	body := `{"tag_name":"v9.9.9","assets":[{"name":"` + asset + `","browser_download_url":"https://example.invalid/` + asset + `"}]}`
	info, ok, upToDate := checkWith(clientWith(fakeTransport{status: 200, body: body}))
	if !ok || upToDate {
		t.Fatal("应发现新版")
	}
	if info.Version != "9.9.9" || info.Current != Version || info.Asset != asset || info.URL == "" {
		t.Fatalf("info = %+v", info)
	}
}

func TestCheckSilentCases(t *testing.T) {
	withVersion(t, "0.1.1")
	asset := AssetName()
	cases := []struct {
		name string
		f    fakeTransport
	}{
		{"HTTP 错误", fakeTransport{status: 500, body: "{}"}},
		{"网络错误", fakeTransport{err: io.ErrUnexpectedEOF}},
		{"坏 JSON", fakeTransport{status: 200, body: "not json"}},
		{"无新版", fakeTransport{status: 200, body: `{"tag_name":"v` + Version + `","assets":[{"name":"` + asset + `","browser_download_url":"https://x"}]}`}},
		{"缺本平台资产", fakeTransport{status: 200, body: `{"tag_name":"v9.9.9","assets":[{"name":"other.bin","browser_download_url":"https://x"}]}`}},
		{"无效协议", fakeTransport{status: 200, body: `{"tag_name":"v9.9.9","assets":[{"name":"` + asset + `","browser_download_url":"ftp://x"}]}`}},
	}
	for _, c := range cases {
		_, ok, upToDate := checkWith(clientWith(c.f))
		if ok {
			t.Fatalf("%s 应静默", c.name)
		}
		if c.name == "无新版" && !upToDate {
			t.Fatal("无新版时应能确认已是最新")
		}
		if c.name != "无新版" && upToDate {
			t.Fatalf("%s 不应确认已是最新", c.name)
		}
	}
}

func executablePayload() []byte {
	var head []byte
	switch runtime.GOOS {
	case "windows":
		head = []byte("MZ")
	case "darwin":
		head = []byte("\xcf\xfa\xed\xfe")
	default:
		head = []byte("\x7fELF")
	}
	return append(head, bytes.Repeat([]byte("wxdl"), 100)...)
}

// fakeExe 在临时目录里造一个「当前可执行文件」，避免测试替换掉 go test 自身。
func fakeExe(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "wxdl")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.WriteFile(exe, []byte("OLD-BINARY"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, dir
}

func assetServer(t *testing.T, payload []byte, extra map[string][]byte) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := extra[r.URL.Path]; ok {
			w.Write(b)
			return
		}
		if r.URL.Path == "/"+AssetName() {
			w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
			w.Write(payload)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, srv.URL + "/" + AssetName()
}

func TestDownloadInstallsAndReplaces(t *testing.T) {
	payload := executablePayload()
	_, url := assetServer(t, payload, nil)
	exe, dir := fakeExe(t)

	res := downloadTo(Info{Version: "9.9.9", Asset: AssetName(), URL: url}, exe, nil)
	if !res.OK || !res.Installed || res.Path != exe {
		t.Fatalf("应完成替换: %+v", res)
	}
	b, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(b, payload) {
		t.Fatalf("新版本未生效: %v, %d bytes", err, len(b))
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".part") || strings.Contains(e.Name(), ".old") {
			t.Fatalf("残留临时文件: %s", e.Name())
		}
	}
}

func TestDownloadChecksSHA256(t *testing.T) {
	payload := executablePayload()
	sum := sha256.Sum256(payload)
	good := fmt.Sprintf("%x  %s\n", sum, AssetName())
	bad := fmt.Sprintf("%064x  %s\n", 0, AssetName())
	for _, c := range []struct {
		name, list string
		wantOK     bool
	}{
		{"校验通过", good, true},
		{"校验失败", bad, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, url := assetServer(t, payload, map[string][]byte{"/checksums.txt": []byte(c.list)})
			exe, _ := fakeExe(t)
			res := downloadTo(Info{Asset: AssetName(), URL: url, ChecksumsURL: srv.URL + "/checksums.txt"}, exe, nil)
			if res.OK != c.wantOK {
				t.Fatalf("res = %+v, want OK=%v", res, c.wantOK)
			}
			b, _ := os.ReadFile(exe)
			if c.wantOK && !bytes.Equal(b, payload) {
				t.Fatal("校验通过时应完成替换")
			}
			if !c.wantOK && !bytes.Equal(b, []byte("OLD-BINARY")) {
				t.Fatal("校验失败时绝不能替换旧版")
			}
		})
	}
}

func TestDownloadRejectsBadAsset(t *testing.T) {
	for _, c := range []struct {
		name    string
		payload []byte
	}{
		{"HTML 错误页", []byte("<html>not a binary</html>")},
		{"空响应", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", fmt.Sprint(len(c.payload)))
				w.Write(c.payload)
			}))
			defer srv.Close()
			exe, _ := fakeExe(t)
			if res := downloadTo(Info{Asset: AssetName(), URL: srv.URL + "/" + AssetName()}, exe, nil); res.OK {
				t.Fatalf("不该安装: %+v", res)
			}
			b, _ := os.ReadFile(exe)
			if !bytes.Equal(b, []byte("OLD-BINARY")) {
				t.Fatal("旧版被破坏了")
			}
		})
	}
}

func TestDownloadRejectsTruncatedAsset(t *testing.T) {
	// 声明比实际长，模拟连接中断；旧版必须保持完好
	payload := executablePayload()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(payload)+10))
		w.Write(payload)
	}))
	defer srv.Close()
	exe, _ := fakeExe(t)
	if res := downloadTo(Info{Asset: AssetName(), URL: srv.URL + "/" + AssetName()}, exe, nil); res.OK {
		t.Fatalf("截断不该成功: %+v", res)
	}
	if b, _ := os.ReadFile(exe); !bytes.Equal(b, []byte("OLD-BINARY")) {
		t.Fatal("旧版被破坏了")
	}
}

func TestInstallFallbackKeepsAsset(t *testing.T) {
	// 指向不存在的「当前 exe」：替换与回滚都失败时，应把下载文件保留下来
	dir := t.TempDir()
	payload := executablePayload()
	exe := filepath.Join(dir, "missing", "wxdl.exe")
	f, err := os.CreateTemp(dir, "wxdl.exe.part-*")
	if err != nil {
		t.Fatal(err)
	}
	f.Write(payload)
	f.Close()
	res := install(f.Name(), exe, AssetName())
	os.Remove(f.Name())
	if !res.OK || res.Installed {
		t.Fatalf("应降级为手动替换: %+v", res)
	}
	if b, err := os.ReadFile(res.Path); err != nil || !bytes.Equal(b, payload) {
		t.Fatalf("下载文件未保留: %v", err)
	}
}

func TestPromptTextAndHandleAnswer(t *testing.T) {
	info := Info{Version: "9.9.9", Current: "0.1.1", Asset: "wxdl-x.exe", URL: "https://x"}
	if got := PromptText(info); got != "wxdl 9.9.9 available (current 0.1.1), download? [y/N] : " {
		t.Fatalf("PromptText = %q", got)
	}
	var out bytes.Buffer
	called := false
	dl := func(Info, func(int64, int64)) Result {
		called = true
		return Result{Path: "C:/wxdl-new.exe", OK: true, Installed: true}
	}

	if quit := HandleAnswer("n", &out, info, dl); quit || called || out.Len() != 0 {
		t.Fatal("拒绝时不应下载也不应输出")
	}
	if quit := HandleAnswer("q", &out, info, dl); !quit || called {
		t.Fatal("q 应退出")
	}
	// 注入的下载实现回调一次进度，模拟真实下载的字节流
	withProgress := func(i Info, cb func(int64, int64)) Result {
		cb(1048576, 2*1048576)
		return dl(i, cb)
	}
	if quit := HandleAnswer("Y", &out, info, withProgress); quit || !called {
		t.Fatal("y 应下载")
	}
	for _, w := range []string{"> downloading... / 1.0 MiB / 2.0 MiB", "> downloading... done", "> saved C:/wxdl-new.exe", "> updated to 9.9.9, restart wxdl"} {
		if !strings.Contains(out.String(), w) {
			t.Fatalf("缺少 %q: %s", w, out.String())
		}
	}

	out.Reset()
	if quit := HandleAnswer("yes", &out, info, func(Info, func(int64, int64)) Result { return Result{} }); quit {
		t.Fatal("失败不该退出交互")
	}
	if !strings.Contains(out.String(), "> download failed") {
		t.Fatalf("应提示下载失败: %s", out.String())
	}
}

func TestHandleAnswerNotInstalled(t *testing.T) {
	var out bytes.Buffer
	HandleAnswer("y", &out, Info{Version: "9.9.9"}, func(Info, func(int64, int64)) Result {
		return Result{Path: "C:/wxdl/wxdl-windows-amd64.exe", OK: true, Installed: false}
	})
	if !strings.Contains(out.String(), "replace it manually") || strings.Contains(out.String(), "updated to") {
		t.Fatalf("降级时应提示手动替换: %s", out.String())
	}
}

func TestCheckDetailedUpToDate(t *testing.T) {
	withVersion(t, "0.1.1")
	_, ok, upToDate := checkWith(clientWith(fakeTransport{
		status: 200,
		body:   `{"tag_name":"v` + Version + `","assets":[]}`,
	}))
	if ok || !upToDate {
		t.Fatalf("ok=%v upToDate=%v", ok, upToDate)
	}
}

// 本地 dev 构建不应查 API，也不应误报「已是最新」。
func TestDevVersionIsSilent(t *testing.T) {
	withVersion(t, "dev")
	if IsReleaseVersion() {
		t.Fatal("dev 不是发布版")
	}
	if _, ok, upToDate := checkWith(clientWith(fakeTransport{status: 200, body: `{"tag_name":"v9.9.9","assets":[]}`})); ok || upToDate {
		t.Fatalf("dev 构建应完全静默: ok=%v upToDate=%v", ok, upToDate)
	}
	if got := DisplayVersion(); got != "wxdl dev" {
		t.Fatalf("DisplayVersion = %q", got)
	}
}

func TestCheckPicksChecksumsAndHTTPAsset(t *testing.T) {
	withVersion(t, "0.1.1")
	asset := AssetName()
	body := `{"tag_name":"v9.9.9","assets":[{"name":"checksums.txt","browser_download_url":"http://proxy/checksums.txt"},{"name":"` + asset + `","browser_download_url":"http://proxy/` + asset + `"}]}`
	info, ok, upToDate := checkWith(clientWith(fakeTransport{status: 200, body: body}))
	if !ok || upToDate {
		t.Fatal("自建代理的 http 资产也应被识别")
	}
	if info.ChecksumsURL != "http://proxy/checksums.txt" || info.URL != "http://proxy/"+asset {
		t.Fatalf("info = %+v", info)
	}
}

func TestProxyURL(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"https://github.com/GooseHost/wxdl/releases/download/v9.9.9/wxdl-windows-amd64.exe", ProxyPrefix + "https://github.com/GooseHost/wxdl/releases/download/v9.9.9/wxdl-windows-amd64.exe"},
		{"https://api.github.com/repos/GooseHost/wxdl/releases/latest", ProxyPrefix + "https://api.github.com/repos/GooseHost/wxdl/releases/latest"},
		{"https://github.com/a/b/archive/main.zip?x=1&y=2", ProxyPrefix + "https://github.com/a/b/archive/main.zip?x=1&y=2"},
		{ProxyPrefix + "https://github.com/a/b/c", ProxyPrefix + "https://github.com/a/b/c"},
		{"http://127.0.0.1:18765/wxdl-linux-amd64", "http://127.0.0.1:18765/wxdl-linux-amd64"},
		{"https://example.invalid/x", "https://example.invalid/x"},
	} {
		if got := ProxyURL(c.in); got != c.want {
			t.Fatalf("ProxyURL(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestDefaultAPIUsesProxy(t *testing.T) {
	if !strings.HasPrefix(API, ProxyPrefix+"https://api.github.com/repos/"+Repo+"/releases/latest") {
		t.Fatalf("默认 API 未走加速: %s", API)
	}
}

func TestCheckProxiesGitHubAssets(t *testing.T) {
	withVersion(t, "0.1.1")
	asset := AssetName()
	raw := "https://github.com/GooseHost/wxdl/releases/download/v9.9.9/"
	body := `{"tag_name":"v9.9.9","assets":[{"name":"checksums.txt","browser_download_url":"` + raw + `checksums.txt"},{"name":"` + asset + `","browser_download_url":"` + raw + asset + `"}]}`
	info, ok, _ := checkWith(clientWith(fakeTransport{status: 200, body: body}))
	if !ok {
		t.Fatal("应发现新版")
	}
	if info.URL != ProxyPrefix+raw+asset || info.ChecksumsURL != ProxyPrefix+raw+"checksums.txt" {
		t.Fatalf("资产未改写为加速地址: %+v", info)
	}
}

func TestDownloadReportsProgress(t *testing.T) {
	payload := executablePayload()
	_, url := assetServer(t, payload, nil)
	exe, _ := fakeExe(t)
	var calls int
	var got, total int64
	res := downloadTo(Info{Asset: AssetName(), URL: url}, exe, func(g, s int64) {
		calls++
		got, total = g, s
	})
	if !res.OK || !res.Installed {
		t.Fatalf("下载未成功: %+v", res)
	}
	if calls == 0 || got != int64(len(payload)) || total != int64(len(payload)) {
		t.Fatalf("进度回调不对: calls=%d got=%d total=%d", calls, got, total)
	}
}

// urlTransport 按请求 URL 决定响应，用于验证加速失败后回退官方地址。
type urlTransport struct {
	seen []string
	fn   func(*http.Request) (*http.Response, error)
}

func (u *urlTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u.seen = append(u.seen, r.URL.String())
	return u.fn(r)
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func binaryResponse(payload []byte) *http.Response {
	h := make(http.Header)
	h.Set("Content-Length", fmt.Sprint(len(payload)))
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(payload)),
		Header:     h,
	}
}

func TestCheckFallsBackToOfficialAPI(t *testing.T) {
	withVersion(t, "0.1.1")
	asset := AssetName()
	raw := "https://github.com/GooseHost/wxdl/releases/download/v9.9.9/"
	rel := `{"tag_name":"v9.9.9","assets":[{"name":"` + asset + `","browser_download_url":"` + raw + asset + `"}]}`
	tr := &urlTransport{fn: func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == defaultAPI {
			return jsonResponse(403, `{"title":"Request denied"}`), nil
		}
		if r.URL.String() == officialAPI {
			return jsonResponse(200, rel), nil
		}
		return jsonResponse(404, ""), nil
	}}
	info, ok, upToDate := checkWith(&http.Client{Transport: tr})
	if !ok || upToDate {
		t.Fatal("加速不可用时回退官方应发现新版")
	}
	if len(tr.seen) != 2 || tr.seen[0] != defaultAPI || tr.seen[1] != officialAPI {
		t.Fatalf("请求顺序不对: %v", tr.seen)
	}
	// 即使 API 走官方，资产仍然先走加速
	if info.URL != ProxyPrefix+raw+asset {
		t.Fatalf("资产未走加速: %q", info.URL)
	}
}

func TestCustomAPIHasNoFallback(t *testing.T) {
	withVersion(t, "0.1.1")
	old := API
	API = "http://127.0.0.1:1/custom"
	t.Cleanup(func() { API = old })
	tr := &urlTransport{fn: func(r *http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	}}
	if _, ok, upToDate := checkWith(&http.Client{Transport: tr}); ok || upToDate {
		t.Fatal("自定义地址失败应静默")
	}
	if len(tr.seen) != 1 {
		t.Fatalf("自定义地址不应回退官方: %v", tr.seen)
	}
}

func TestDownloadFallsBackFromProxy(t *testing.T) {
	payload := executablePayload()
	raw := "https://github.com/GooseHost/wxdl/releases/download/v9.9.9/" + AssetName()
	tr := &urlTransport{fn: func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == ProxyPrefix+raw {
			return jsonResponse(403, `{"title":"Request denied"}`), nil
		}
		if r.URL.String() == raw {
			return binaryResponse(payload), nil
		}
		return jsonResponse(404, ""), nil
	}}
	exe, _ := fakeExe(t)
	res := downloadTo(Info{Version: "9.9.9", Asset: AssetName(), URL: ProxyPrefix + raw}, exe, nil, &http.Client{Transport: tr})
	if !res.OK || !res.Installed {
		t.Fatalf("加速失败应回退官方完成安装: %+v (请求: %v)", res, tr.seen)
	}
	if b, _ := os.ReadFile(exe); !bytes.Equal(b, payload) {
		t.Fatal("回退后落盘内容不对")
	}
	if len(tr.seen) != 2 || tr.seen[0] != ProxyPrefix+raw || tr.seen[1] != raw {
		t.Fatalf("资产回退顺序不对: %v", tr.seen)
	}
}

func TestDownloadNoFallbackForNonProxyURL(t *testing.T) {
	tr := &urlTransport{fn: func(r *http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	}}
	exe, _ := fakeExe(t)
	if res := downloadTo(Info{Asset: AssetName(), URL: "https://example.invalid/" + AssetName()}, exe, nil, &http.Client{Transport: tr}); res.OK {
		t.Fatal("非加速地址失败不应重试")
	}
	if len(tr.seen) != 1 {
		t.Fatalf("不该有第二次请求: %v", tr.seen)
	}
}
