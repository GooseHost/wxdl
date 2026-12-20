package media

import (
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wxdl/internal/netutil"
	"wxdl/internal/resolve"
)

func TestDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != resolve.UserAgent || r.Header.Get("Referer") != resolve.PreviewHost+"/" {
			t.Errorf("请求头不对: %v", r.Header)
		}
		w.Write(make([]byte, 1024))
	}))
	defer srv.Close()
	client := netutil.NewClient(5*time.Second, false)
	dir := t.TempDir()

	dst := filepath.Join(dir, "a.bin")
	var progressCalls int
	var lastGot, lastTotal int64
	n, err := Download(client, srv.URL, dst, 2048, func(got, total int64) {
		progressCalls++
		lastGot, lastTotal = got, total
	})
	if err != nil || n != 1024 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if progressCalls == 0 || lastGot != 1024 || lastTotal != 1024 {
		t.Fatalf("进度回调不对: calls=%d got=%d total=%d", progressCalls, lastGot, lastTotal)
	}
	if st, err := os.Stat(dst); err != nil || st.Size() != 1024 {
		t.Fatal("文件没有完整落盘")
	}

	limited := filepath.Join(dir, "b.bin")
	_, err = Download(client, srv.URL, limited, 512)
	if err == nil || !IsSizeLimit(err) {
		t.Fatalf("超限应返回 SizeLimitExceededError, got %v", err)
	}
	if _, err := os.Stat(limited); !os.IsNotExist(err) {
		t.Fatal("超限时半成品应被删除")
	}
}

func TestInspectCover(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cover.jpg")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	if err := jpeg.Encode(f, img, nil); err != nil {
		t.Fatal(err)
	}
	f.Close()
	w, h, err := InspectCover(p)
	if err != nil || w != 32 || h != 16 {
		t.Fatalf("w=%d h=%d err=%v", w, h, err)
	}
	bad := filepath.Join(filepath.Dir(p), "bad.jpg")
	os.WriteFile(bad, []byte("nope"), 0o644)
	if _, _, err := InspectCover(bad); err == nil {
		t.Fatal("坏图应报错")
	}
}
