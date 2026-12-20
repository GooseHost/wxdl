package resolve

import "testing"

func TestParseShareID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://weixin.qq.com/sph/AbCd1234_", "AbCd1234_"},
		{"分享给你 https://weixin.qq.com/sph/xyzABC 快看", "xyzABC"},
		{"https://channels.weixin.qq.com/finder-preview/pages/sph?id=XYZ123", "XYZ123"},
		{"https://example.com/a?id=abcdef&x=1", "abcdef"},
		{"AbCdEF123", "AbCdEF123"},
		{"  aBc123  ", "aBc123"},
	}
	for _, c := range cases {
		got, err := ParseShareID(c.in)
		if err != nil || got != c.want {
			t.Fatalf("%q -> %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := ParseShareID("这不是链接"); err == nil || !IsKind(err, ErrInvalidLink) {
		t.Fatal("无效输入应返回 ErrInvalidLink")
	}
}

func TestParseCount(t *testing.T) {
	cases := []struct {
		in   any
		want any
	}{
		{"255", 255},
		{"1.2万", 12000},
		{"10万+", 100000},
		{"1.5亿", 150000000},
		{"1,234", 1234},
		{"", 0},
		{nil, 0},
		{float64(12.9), 12},
		{"说不清", "说不清"},
	}
	for _, c := range cases {
		if got := ParseCount(c.in); got != c.want {
			t.Fatalf("ParseCount(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestStripHTML(t *testing.T) {
	got := StripHTML("  a<br/>b<b>粗</b>&amp;  c  ")
	if got != "a b粗& c" {
		t.Fatalf("got %q", got)
	}
}

func TestBuildMeta(t *testing.T) {
	feed := map[string]any{
		"data": map[string]any{
			"feedInfo": map[string]any{
				"description": "标题", "createtime": float64(1700000000),
				"likeCountFmt": "1.2万", "favCountFmt": "3", "forwardCountFmt": "10万+", "commentCountFmt": "5",
				"picInfo": []any{map[string]any{"url": "u1"}},
			},
			"authorInfo": map[string]any{"nickname": "作者"},
			"errMsg":     map[string]any{"title": "<b>提示</b>"},
		},
	}
	m := BuildMeta("abc123", feed)
	if m["id"] != "abc123" || m["author"] != "作者" || m["pic_count"] != 1 {
		t.Fatalf("meta = %v", m)
	}
	if m["notice"] != "提示" || m["video_file"] != nil || m["cover_file"] != nil {
		t.Fatalf("meta = %v", m)
	}
	i := m["interactions"].(map[string]any)
	if i["like"] != 12000 || i["forward"] != 100000 {
		t.Fatalf("interactions = %v", i)
	}
	if iso, ok := m["create_time_iso"].(string); !ok || iso[:4] != "2023" {
		t.Fatalf("create_time_iso = %v", m["create_time_iso"])
	}
}
