package batch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wxdl/internal/app"
)

func quiet() app.Loggers {
	return app.Loggers{Info: func(string) {}, Err: func(string) {}}
}

func TestShortID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://weixin.qq.com/sph/AbC_123", "AbC_123"},
		{"https://x.com/a?id=XYZ99&b=1", "XYZ99"},
		{"Bare123", "Bare123"},
		{"随便一段文字", ""},
	}
	for _, c := range cases {
		if got := shortID(c.in); got != c.want {
			t.Fatalf("shortID(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestReadLinks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "links.txt")
	content := "\n# 注释\nhttps://weixin.qq.com/sph/AAAAAA\n  https://weixin.qq.com/sph/AAAAAA  \n\nBBBBBB\n# AAAAAA\nCCCCCC\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readLinks(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "https://weixin.qq.com/sph/AAAAAA" || got[2] != "CCCCCC" {
		t.Fatalf("got %#v", got)
	}
}

func TestRunSkipsExisting(t *testing.T) {
	dir := t.TempDir()
	list := filepath.Join(dir, "links.txt")
	os.WriteFile(list, []byte("# 注释\nhttps://weixin.qq.com/sph/AAAAAA\nhttps://weixin.qq.com/sph/AAAAAA\n"), 0o644)
	// 预置产物，该条应被直接跳过，不触发任何网络请求
	outDir := filepath.Join(dir, "out")
	os.MkdirAll(filepath.Join(outDir, "AAAAAA"), 0o755)
	os.WriteFile(filepath.Join(outDir, "AAAAAA", "video.mp4"), []byte("already here"), 0o644)

	opt := Options{Out: outDir, MinGap: 0, MaxGap: 0, PerMin: 6, MinFreeMB: 0}
	rc := Run(list, opt, quiet())
	if rc != app.ExitOK {
		t.Fatalf("rc = %d, want 0", rc)
	}
	b, err := os.ReadFile(filepath.Join(outDir, "batch.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), "time\tid\trc\tseconds\tlink\n") {
		t.Fatalf("TSV 表头不对: %q", string(b))
	}
}

func TestRunBadSettings(t *testing.T) {
	if rc := Run("whatever", Options{MinGap: 10, MaxGap: 5, PerMin: 6}, quiet()); rc != app.ExitUsage {
		t.Fatalf("间隔设置错误应返回用法错误，got %d", rc)
	}
	if rc := Run("whatever", Options{MinGap: 0, MaxGap: 0, PerMin: 0}, quiet()); rc != app.ExitUsage {
		t.Fatalf("限速为 0 应返回用法错误，got %d", rc)
	}
}

func TestFreeMB(t *testing.T) {
	if n := freeMB(t.TempDir()); n < 0 {
		t.Fatalf("取磁盘可用空间失败: %d", n)
	}
}

func TestDownloadedVideoNamedFile(t *testing.T) {
	dir := t.TempDir()
	name := "测试标题——测试作者.mp4"
	os.WriteFile(filepath.Join(dir, name), []byte("video"), 0o644)
	os.WriteFile(filepath.Join(dir, "meta.json"),
		[]byte(`{"video_file":"`+name+`"}`), 0o644)
	if got := downloadedVideo(dir); got != name {
		t.Fatalf("got %q, want %q", got, name)
	}
}

func TestDownloadedVideoFallback(t *testing.T) {
	dir := t.TempDir()
	if got := downloadedVideo(dir); got != "" {
		t.Fatalf("空目录应返回空串, got %q", got)
	}
	os.WriteFile(filepath.Join(dir, "video.mp4"), []byte("old"), 0o644)
	if got := downloadedVideo(dir); got != "video.mp4" {
		t.Fatalf("旧产物应兼容: %q", got)
	}
	os.Remove(filepath.Join(dir, "video.mp4"))
	os.WriteFile(filepath.Join(dir, "任意名字.mp4"), []byte("new"), 0o644)
	if got := downloadedVideo(dir); got != "任意名字.mp4" {
		t.Fatalf("应兜底扫描 mp4: %q", got)
	}
}

func TestRunSkipsNamedVideo(t *testing.T) {
	dir := t.TempDir()
	list := filepath.Join(dir, "links.txt")
	os.WriteFile(list, []byte("https://weixin.qq.com/sph/BBBBBB\n"), 0o644)
	outDir := filepath.Join(dir, "out")
	idDir := filepath.Join(outDir, "BBBBBB")
	os.MkdirAll(idDir, 0o755)
	os.WriteFile(filepath.Join(idDir, "标题——作者.mp4"), []byte("already here"), 0o644)
	os.WriteFile(filepath.Join(idDir, "meta.json"), []byte(`{"video_file":"标题——作者.mp4"}`), 0o644)

	var started int
	opt := Options{
		Out: outDir, MinGap: 0, MaxGap: 0, PerMin: 6, MinFreeMB: 0,
		OnItemStart: func() { started++ },
		OnItemEnd:   func() { started += 100 },
	}
	if rc := Run(list, opt, quiet()); rc != app.ExitOK {
		t.Fatalf("rc = %d", rc)
	}
	if started != 0 {
		t.Fatalf("跳过项不应触发进度钩子: %d", started)
	}
}

func TestRunItemHooks(t *testing.T) {
	dir := t.TempDir()
	list := filepath.Join(dir, "links.txt")
	os.WriteFile(list, []byte("随便一段文字\n"), 0o644)
	var events []string
	opt := Options{
		Out: filepath.Join(dir, "out"), MinGap: 0, MaxGap: 0, PerMin: 6, MinFreeMB: 0,
		Base:        app.Options{MaxMB: 1},
		OnItemStart: func() { events = append(events, "start") },
		OnItemEnd:   func() { events = append(events, "end") },
	}
	Run(list, opt, quiet())
	if strings.Join(events, ",") != "start,end" {
		t.Fatalf("钩子顺序/次数不对: %v", events)
	}
}
