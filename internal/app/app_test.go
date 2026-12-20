package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteMeta(t *testing.T) {
	dir := t.TempDir()
	meta := map[string]any{"id": "abc", "description": "<标题> & 说明"}
	path, err := WriteMeta(dir, meta)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "meta.json") {
		t.Fatalf("path = %s", path)
	}
	if !strings.Contains(string(b), "<标题> & 说明") {
		t.Fatalf("中文或 HTML 字符被转义了: %s", b)
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back["id"] != "abc" {
		t.Fatalf("back = %v", back)
	}
}
