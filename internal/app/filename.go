// Package app 的视频落盘命名：按 {description}——{author}.mp4 生成安全文件名。
package app

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"wxdl/internal/resolve"
)

const (
	nameSep           = "——"
	fallbackVideoName = "video.mp4"
	maxNameFieldBytes = 120
	maxNameTotalBytes = 2*maxNameFieldBytes + len(nameSep)
	illegalNameChars  = `<>:"/\|?*`
)

var reservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true,
	"COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true,
	"LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// cleanNamePart 替换文件名非法字符、折叠空白、按字节安全截断（不切坏 UTF-8）。
func cleanNamePart(s string, maxBytes int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsControl(r) || strings.ContainsRune(illegalNameChars, r) {
			r = ' '
		}
		if unicode.IsSpace(r) {
			if b.Len() == 0 || space {
				continue
			}
			space = true
			b.WriteRune(' ')
			continue
		}
		space = false
		if b.Len()+utf8.RuneLen(r) > maxBytes {
			break
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	out = strings.Trim(out, ".")
	return strings.TrimSpace(out)
}

func metaString(v any) string {
	s, ok := v.(string)
	if !ok || s == "" {
		return ""
	}
	return resolve.StripHTML(s)
}

// VideoFileName 从元数据生成文件名；字段缺失或清洗后为空时逐级回退，
// 最终回退到 video.mp4，保证总是拿到一个可落盘的名字。
func VideoFileName(meta map[string]any) string {
	desc := cleanNamePart(metaString(meta["description"]), maxNameFieldBytes)
	author := cleanNamePart(metaString(meta["author"]), maxNameFieldBytes)
	var base string
	switch {
	case desc != "" && author != "":
		base = desc + nameSep + author
	case desc != "":
		base = desc
	case author != "":
		base = author
	default:
		return fallbackVideoName
	}
	base = cleanNamePart(base, maxNameTotalBytes)
	if base == "" {
		return fallbackVideoName
	}
	if reservedNames[strings.ToUpper(base)] {
		base = "_" + base
	}
	return base + ".mp4"
}
