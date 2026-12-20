package update

import (
	"bytes"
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
		{"v0.1", "0.1.0", false},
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
		{"非 https 地址", fakeTransport{status: 200, body: `{"tag_name":"v9.9.9","assets":[{"name":"` + asset + `","browser_download_url":"http://x"}]}`}},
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

func TestDownload(t *testing.T) {
	asset := "wxdl-test-asset.bin"
	payload := bytes.Repeat([]byte("wxdl"), 100)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+asset {
			http.NotFound(w, r)
			return
		}
		w.Write(payload)
	}))
	defer server.Close()

	exe, err := os.Executable()
	if err != nil {
		t.Skip("拿不到可执行文件路径")
	}
	dst := filepath.Join(filepath.Dir(exe), asset)
	defer os.Remove(dst)
	defer os.Remove(dst + ".part")

	info := Info{Version: "9.9.9", Current: Version, Asset: asset, URL: server.URL + "/" + asset}
	got, ok := Download(info)
	if !ok {
		t.Fatal("下载应成功")
	}
	if got != dst {
		t.Fatalf("path = %q want %q", got, dst)
	}
	b, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(b, payload) {
		t.Fatalf("内容不对: %v", err)
	}
	if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
		t.Fatal("半成品未清理")
	}
}

func TestPromptTextAndHandleAnswer(t *testing.T) {
	info := Info{Version: "9.9.9", Current: "0.1.1", Asset: "wxdl-x.exe", URL: "https://x"}
	if got := PromptText(info); got != "wxdl 9.9.9 available (current 0.1.1), download? [y/N] : " {
		t.Fatalf("PromptText = %q", got)
	}
	var out bytes.Buffer
	called := false
	dl := func(Info) (string, bool) { called = true; return "C:/wxdl-new.exe", true }

	if quit := HandleAnswer("n", &out, info, dl); quit || called || out.Len() != 0 {
		t.Fatal("拒绝时不应下载也不应输出")
	}
	if quit := HandleAnswer("q", &out, info, dl); !quit || called {
		t.Fatal("q 应退出")
	}
	if quit := HandleAnswer("Y", &out, info, dl); quit || !called {
		t.Fatal("y 应下载")
	}
	for _, w := range []string{"> downloading...", "> saved C:/wxdl-new.exe"} {
		if !strings.Contains(out.String(), w) {
			t.Fatalf("缺少 %q: %s", w, out.String())
		}
	}

	out.Reset()
	if quit := HandleAnswer("yes", &out, info, func(Info) (string, bool) { return "", false }); quit {
		t.Fatal("失败不该退出交互")
	}
	if !strings.Contains(out.String(), "> download failed") {
		t.Fatalf("应提示下载失败: %s", out.String())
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
