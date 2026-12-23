package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestBannerIsFirstOutput(t *testing.T) {
	var b bytes.Buffer
	printBannerTo(&b)
	got := b.String()

	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 15 {
		t.Fatalf("字符画应有 15 行, 实际 %d", len(lines))
	}
	// 末尾补一个空行，与后续输出隔开
	if !strings.HasSuffix(got, "\n\n") {
		t.Fatal("字符画后应有一个空行")
	}
}

// 顶部四行是 d/l 的上升部，必须留在右侧原稿位置。
// 历史 bug：把它们左侧的 70 列缩进当空白 strip 掉，字符画上半截跑到左上角。
func TestBannerTopIndentIntact(t *testing.T) {
	lines := strings.Split(strings.TrimRight(banner, "\n"), "\n")
	want := []string{
		"                                                                      :*##*    -###=",
		"                                                                      +@@@%    #@@@+",
		"                                                                      *@@@+    %@@@-",
		"                                                                     .#@@@-   :@@@#.",
	}
	for i, w := range want {
		if lines[i] != w {
			t.Fatalf("第 %d 行顶部缩进/内容不对:\n got %q\nwant %q", i+1, lines[i], w)
		}
	}
	// 第 5 行起是 wxdl 主体，最宽 84 列
	if lines[4] != ":===-                      .====.:=====.        :====-      :========*@@@%.   =@@@*." {
		t.Fatalf("第 5 行不对: %q", lines[4])
	}
}

// 字符画本体与用户给的原稿一致：15 行、84 列、604 个笔画字符、纯 ASCII。
func TestBannerUnchanged(t *testing.T) {
	if got := bannerWidth(); got != 84 {
		t.Fatalf("bannerWidth = %d, 应为 84", got)
	}
	strokes := 0
	for _, c := range banner {
		if c != ' ' && c != '\n' {
			strokes++
		}
	}
	if strokes != 604 {
		t.Fatalf("笔画字符数 = %d, 应为 604", strokes)
	}
	for i, c := range banner {
		if c > 0x7e || (c < 0x20 && c != '\n') {
			t.Fatalf("位置 %d 出现非 ASCII/控制字符 %q", i, c)
		}
	}
}

// 控制台至少要比字符画宽 2 列，避免写满行末触发折行。
func TestDesiredConsoleCols(t *testing.T) {
	if got := desiredConsoleCols(); got != 86 {
		t.Fatalf("desiredConsoleCols = %d, 应为 86", got)
	}
}
