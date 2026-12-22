package repl

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"wxdl/internal/app"
	"wxdl/internal/update"
)

func testDeps() Deps {
	return Deps{
		LoadCookie: func() (string, string) { return "", "未登录" },
		SaveCookie: func(value, path string) (string, error) { return "/tmp/wxdl_test.cookie", nil },
		Download: func(link string, opt app.Options) (int, string, string) {
			return app.ExitOK, "/tmp/out/ABCDEF/video.mp4", ""
		},
		DefaultOut: "out",
		MaxMB:      10,
	}
}

func TestLoginThenDownloadThenExit(t *testing.T) {
	in := strings.NewReader("user123\ntoken456\nhttps://weixin.qq.com/sph/ABCDEF\n\nq\n")
	var out bytes.Buffer
	var gotOpt app.Options
	var gotLink string
	d := testDeps()
	d.SaveCookie = func(value, path string) (string, error) {
		if !strings.Contains(value, "hy_user=user123") || !strings.Contains(value, "hy_token=token456") {
			t.Fatalf("保存的 Cookie 不对: %s", value)
		}
		return "/tmp/wxdl_test.cookie", nil
	}
	d.Download = func(link string, opt app.Options) (int, string, string) {
		gotLink, gotOpt = link, opt
		if opt.Progress != nil {
			opt.Progress(1024, 2048)
		}
		return app.ExitOK, "/tmp/out/ABCDEF/video.mp4", ""
	}
	if rc := run(in, &out, d); rc != app.ExitOK {
		t.Fatalf("rc = %d", rc)
	}
	s := out.String()
	for _, want := range []string{
		"welcome wxdl please login", "copy 'hy_user' here", "copy 'hy_token' here",
		"login successfully", "you can download video now", "Enter the video URL",
		"where do you want to download", "downloading...", "download successfully !",
		"here is your video :", "enter q to exit wxdl", "bye",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("输出缺少 %q:\n%s", want, s)
		}
	}
	if gotLink != "https://weixin.qq.com/sph/ABCDEF" {
		t.Fatalf("link = %q", gotLink)
	}
	if gotOpt.Out != "out" || gotOpt.MaxMB != 10 {
		t.Fatalf("opt = %+v", gotOpt)
	}
	if !strings.Contains(gotOpt.Cookie, "hy_user=user123") || !strings.Contains(gotOpt.Cookie, "hy_token=token456") {
		t.Fatalf("cookie 没传给下载: %s", gotOpt.Cookie)
	}
	if !strings.Contains(s, "/tmp/out/ABCDEF/video.mp4") {
		t.Fatal("没有打印视频路径")
	}
}

func TestAlreadyLoggedIn(t *testing.T) {
	in := strings.NewReader("q\n")
	var out bytes.Buffer
	d := testDeps()
	d.LoadCookie = func() (string, string) { return "hy_user=u; hy_token=t", "/tmp/cookie" }
	if rc := run(in, &out, d); rc != app.ExitOK {
		t.Fatalf("rc = %d", rc)
	}
	s := out.String()
	if !strings.Contains(s, "already logged in") || strings.Contains(s, "copy 'hy_user' here") {
		t.Fatalf("已有登录态时应跳过登录:\n%s", s)
	}
}

func TestCustomOutDir(t *testing.T) {
	in := strings.NewReader("u\nt\nhttps://weixin.qq.com/sph/ABCDEF\n/data/myvideos\nq\n")
	var out bytes.Buffer
	d := testDeps()
	d.Download = func(link string, opt app.Options) (int, string, string) {
		if opt.Out != "/data/myvideos" {
			t.Fatalf("Out = %q", opt.Out)
		}
		return app.ExitOK, "/data/myvideos/ABCDEF/video.mp4", ""
	}
	run(in, &out, d)
}

func TestEmptyCookieFieldFails(t *testing.T) {
	in := strings.NewReader("u\n\n")
	var out bytes.Buffer
	d := testDeps()
	if rc := run(in, &out, d); rc != app.ExitError {
		t.Fatalf("rc = %d", rc)
	}
	if !strings.Contains(out.String(), "login failed") {
		t.Fatalf("out = %s", out.String())
	}
}

func TestQuitAtUrlPrompt(t *testing.T) {
	in := strings.NewReader("u\nt\nq\n")
	var out bytes.Buffer
	d := testDeps()
	called := false
	d.Download = func(string, app.Options) (int, string, string) { called = true; return 0, "", "" }
	if rc := run(in, &out, d); rc != app.ExitOK || called {
		t.Fatal("在 URL 提示处 q 应直接退出，不触发下载")
	}
}

func TestIsQuitOnlyQ(t *testing.T) {
	for _, c := range []struct {
		in   string
		want bool
	}{
		{"q", true}, {"Q", true}, {" q ", true},
		{"esc", false}, {"ESC", false}, {"exit", false}, {"quit", false},
		{"", false}, {"qq", false}, {"https://weixin.qq.com/sph/ABCDEF", false},
	} {
		if got := isQuit(c.in); got != c.want {
			t.Fatalf("isQuit(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// esc 已删掉：现在它就是普通输入，不再触发退出。
func TestEscIsNotQuit(t *testing.T) {
	in := strings.NewReader("u\nt\nesc\n\nq\n")
	var out bytes.Buffer
	d := testDeps()
	called := false
	d.Download = func(link string, opt app.Options) (int, string, string) {
		called = true
		if link != "esc" {
			t.Fatalf("link = %q", link)
		}
		return app.ExitOK, "/tmp/out/ABCDEF/video.mp4", ""
	}
	if rc := run(in, &out, d); rc != app.ExitOK {
		t.Fatalf("rc = %d", rc)
	}
	if !called {
		t.Fatal("esc 现在应被当作普通链接继续下载，而不是退出")
	}
	if strings.Contains(out.String(), "enter esc to exit") {
		t.Fatal("不应再出现 esc 提示")
	}
}

func TestDownloadFailure(t *testing.T) {
	in := strings.NewReader("u\nt\nABCDEF\n\nq\n")
	var out bytes.Buffer
	d := testDeps()
	d.Download = func(string, app.Options) (int, string, string) { return app.ExitError, "", "" }
	if rc := run(in, &out, d); rc != app.ExitOK {
		t.Fatalf("单条失败不应结束交互，rc = %d", rc)
	}
	if !strings.Contains(out.String(), "download failed") {
		t.Fatalf("out = %s", out.String())
	}
}

func updateInfo() update.Info {
	return update.Info{Version: "9.9.9", Current: "0.1.1", Asset: "wxdl-test.exe", URL: "https://example.invalid/x"}
}

func TestOfferUpdateSilentWhenNone(t *testing.T) {
	in := strings.NewReader("q\n")
	var out bytes.Buffer
	d := testDeps()
	d.CheckUpdate = func() (update.Info, bool) { return update.Info{}, false }
	d.DownloadUpdate = func(update.Info, func(int64, int64)) update.Result { t.Fatal("不该下载"); return update.Result{} }
	if quit := offerUpdate(bufio.NewScanner(in), &out, d, true); quit {
		t.Fatal("无更新不该退出")
	}
	if out.String() != "" {
		t.Fatalf("无更新必须完全静默: %q", out.String())
	}
}

func TestOfferUpdateYes(t *testing.T) {
	in := strings.NewReader("y\n")
	var out bytes.Buffer
	d := testDeps()
	d.CheckUpdate = func() (update.Info, bool) { return updateInfo(), true }
	d.DownloadUpdate = func(_ update.Info, cb func(int64, int64)) update.Result {
		cb(1048576, 2*1048576)
		return update.Result{Path: "C:/wxdl/wxdl-test.exe", OK: true, Installed: true}
	}
	if quit := offerUpdate(bufio.NewScanner(in), &out, d, true); quit {
		t.Fatal("不该退出")
	}
	for _, want := range []string{"wxdl 9.9.9 available (current 0.1.1)", "download? [y/N]", "> downloading...", "> saved C:/wxdl/wxdl-test.exe", "> updated to 9.9.9"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("缺少 %q:\n%s", want, out.String())
		}
	}
}

func TestOfferUpdateNo(t *testing.T) {
	in := strings.NewReader("n\n")
	var out bytes.Buffer
	d := testDeps()
	d.CheckUpdate = func() (update.Info, bool) { return updateInfo(), true }
	d.DownloadUpdate = func(update.Info, func(int64, int64)) update.Result { t.Fatal("不该下载"); return update.Result{} }
	offerUpdate(bufio.NewScanner(in), &out, d, true)
	if strings.Contains(out.String(), "downloading...") {
		t.Fatal("拒绝后不该下载")
	}
}

func TestOfferUpdateQuit(t *testing.T) {
	in := strings.NewReader("q\n")
	var out bytes.Buffer
	d := testDeps()
	d.CheckUpdate = func() (update.Info, bool) { return updateInfo(), true }
	d.DownloadUpdate = func(update.Info, func(int64, int64)) update.Result { t.Fatal("不该下载"); return update.Result{} }
	if quit := offerUpdate(bufio.NewScanner(in), &out, d, true); !quit {
		t.Fatal("输入 q 应退出")
	}
}

func TestOfferUpdateDownloadFail(t *testing.T) {
	in := strings.NewReader("y\n")
	var out bytes.Buffer
	d := testDeps()
	d.CheckUpdate = func() (update.Info, bool) { return updateInfo(), true }
	d.DownloadUpdate = func(update.Info, func(int64, int64)) update.Result { return update.Result{} }
	offerUpdate(bufio.NewScanner(in), &out, d, true)
	if !strings.Contains(out.String(), "> download failed") {
		t.Fatalf("应提示下载失败:\n%s", out.String())
	}
}

func TestUpdateOfferInRun(t *testing.T) {
	in := strings.NewReader("y\nq\n")
	var out bytes.Buffer
	d := testDeps()
	d.LoadCookie = func() (string, string) { return "hy_user=u; hy_token=t", "/tmp/cookie" }
	d.CheckUpdate = func() (update.Info, bool) { return updateInfo(), true }
	d.DownloadUpdate = func(_ update.Info, cb func(int64, int64)) update.Result {
		cb(1048576, -1)
		return update.Result{Path: "/tmp/wxdl-test.exe", OK: true, Installed: true}
	}
	if rc := run(in, &out, d); rc != app.ExitOK {
		t.Fatalf("rc = %d", rc)
	}
	for _, want := range []string{"welcome wxdl please login", "wxdl 9.9.9 available", "> saved /tmp/wxdl-test.exe", "> updated to 9.9.9", "already logged in", "bye"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("缺少 %q:\n%s", want, out.String())
		}
	}
}
