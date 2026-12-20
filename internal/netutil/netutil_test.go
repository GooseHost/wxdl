package netutil

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPostJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if r.Method != http.MethodPost || body["hello"] != "world" {
			t.Errorf("请求不对: %s %v", r.Method, body)
		}
		if r.Header.Get("X-Test") != "yes" {
			t.Error("自定义头没带上")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"errCode":0,"data":{"ok":true}}`))
	}))
	defer srv.Close()
	m, resp, err := PostJSON(NewClient(5*time.Second, false), srv.URL,
		map[string]any{"hello": "world"}, map[string]string{"X-Test": "yes"})
	if err != nil || resp.StatusCode != 200 || m["errCode"] != float64(0) {
		t.Fatalf("m=%v resp=%v err=%v", m, resp, err)
	}
}

func TestNoRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://weixin.qq.com/sph/ABCDEF123", http.StatusFound)
	}))
	defer srv.Close()
	resp, err := NewClient(5*time.Second, true).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "https://weixin.qq.com/sph/ABCDEF123" {
		t.Fatalf("status=%d loc=%s", resp.StatusCode, resp.Header.Get("Location"))
	}
}
