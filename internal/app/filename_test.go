package app

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestVideoFileName(t *testing.T) {
	cases := []struct {
		name   string
		desc   any
		author any
		want   string
	}{
		{"正常", "测试标题", "测试作者", "测试标题——测试作者.mp4"},
		{"英文", "a clip", "someone", "a clip——someone.mp4"},
		{"只有描述", "只有标题", "", "只有标题.mp4"},
		{"只有作者", "", "作者", "作者.mp4"},
		{"都为空", "", "", "video.mp4"},
		{"非字符串", 123, nil, "video.mp4"},
		{"非法字符", "a/b:c?d*e|f", "x&lt;y&gt;z", "a b c d e f——x y z.mp4"},
		{"HTML 标签", "<b>标题</b><br>副标题", "作者", "标题 副标题——作者.mp4"},
		{"换行与控制符", "第一行\n第二行\t\r", "作\x00者", "第一行 第二行——作 者.mp4"},
		{"首尾点空格", "  ..标题..  ", " .作者. ", "标题——作者.mp4"},
		{"路径穿越", "../evil", "", "evil.mp4"},
		{"保留名", "CON", "", "_CON.mp4"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := VideoFileName(map[string]any{"description": c.desc, "author": c.author})
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
			if strings.ContainsAny(got, `<>:"/\|?*`) || strings.ContainsAny(got, "\r\n\x00") {
				t.Fatalf("文件名仍含非法字符: %q", got)
			}
			if !strings.HasSuffix(got, ".mp4") || !utf8.ValidString(got) {
				t.Fatalf("后缀或 UTF-8 不对: %q", got)
			}
		})
	}
}

func TestVideoFileNameLong(t *testing.T) {
	long := strings.Repeat("中文标题", 100) + strings.Repeat("x", 300)
	author := strings.Repeat("作者", 100)
	got := VideoFileName(map[string]any{"description": long, "author": author})
	if !utf8.ValidString(got) || !strings.HasSuffix(got, ".mp4") {
		t.Fatalf("长名字不合法: %q", got)
	}
	if len(got) > maxNameTotalBytes+len(".mp4") {
		t.Fatalf("未截断: %d 字节", len(got))
	}
}

func TestCleanNamePartKeepsUTF8(t *testing.T) {
	got := cleanNamePart("😀 emoji 中文", 7)
	if !utf8.ValidString(got) || len(got) > 7 {
		t.Fatalf("截断切坏了 UTF-8: %q", got)
	}
}
