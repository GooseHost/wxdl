package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCookie(t *testing.T) {
	m := ParseCookie("hy_user=abc; hy_token= xyz ; other=1")
	if m["hy_user"] != "abc" || m["hy_token"] != "xyz" || len(m) != 3 {
		t.Fatalf("m = %v", m)
	}
}

func TestMissingFields(t *testing.T) {
	if got := MissingFields("hy_user=a"); len(got) != 1 || got[0] != "hy_token" {
		t.Fatalf("got %v", got)
	}
	if got := MissingFields("hy_user=a; hy_token=b"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestSaveCookie(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "yuanbao.cookie")
	out, err := SaveCookie("hy_user=abc; hy_token=def", path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "hy_source=web") {
		t.Fatalf("saved = %q", string(b))
	}
	st, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %v", st.Mode().Perm())
	}
	if _, err := SaveCookie("hy_user=only", path); err == nil {
		t.Fatal("缺字段应被拒绝")
	}
}

func TestEnv(t *testing.T) {
	if got := Env(EnvCookieValue); got != "" {
		t.Fatalf("未设置时应为空: %q", got)
	}
	t.Setenv("WXDL_YUANBAO_COOKIE", "  current-value  ")
	if got := Env(EnvCookieValue); got != "current-value" {
		t.Fatalf("Env 应去掉首尾空白: %q", got)
	}
	if got, src := LoadCookie(""); got != "current-value" || !strings.Contains(src, "WXDL_YUANBAO_COOKIE") {
		t.Fatalf("LoadCookie = %q, %q", got, src)
	}
}
