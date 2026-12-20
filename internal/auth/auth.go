// Package auth 约定并读取元宝网页端的登录态（Cookie）。
// 任何函数都不把 Cookie 的值写进日志或错误信息。
package auth

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	EnvCookieValue = "WXDL_YUANBAO_COOKIE" // 直接放 Cookie 字符串
	EnvCookieFile  = "WXDL_COOKIE_FILE"    // Cookie 文件路径
	EnvStateDir    = "WXDL_STATE_DIR"      // 状态目录
)

// Env 读取一个 WXDL_* 环境变量并去掉首尾空白。
func Env(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

var RequiredFields = []string{"hy_user", "hy_token"}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// StateDir 返回状态目录，默认 ~/.config/wxdl。
func StateDir() string {
	if custom := Env(EnvStateDir); custom != "" {
		p, err := filepath.Abs(expandHome(custom))
		if err == nil {
			return p
		}
		return expandHome(custom)
	}
	base := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ".config/wxdl"
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "wxdl")
}

// CookieFile 优先级：命令行参数 > WXDL_COOKIE_FILE > <状态目录>/yuanbao.cookie
func CookieFile(cliPath string) string {
	for _, cand := range []string{cliPath, Env(EnvCookieFile)} {
		if strings.TrimSpace(cand) != "" {
			p, err := filepath.Abs(expandHome(strings.TrimSpace(cand)))
			if err == nil {
				return p
			}
			return expandHome(strings.TrimSpace(cand))
		}
	}
	return filepath.Join(StateDir(), "yuanbao.cookie")
}

// ParseCookie 把 Cookie 请求头拆成字典。
func ParseCookie(s string) map[string]string {
	out := make(map[string]string)
	for _, item := range strings.Split(s, ";") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if i := strings.Index(item, "="); i >= 0 {
			k := strings.TrimSpace(item[:i])
			v := strings.TrimSpace(item[i+1:])
			if k != "" {
				out[k] = v
			}
		}
	}
	return out
}

// MissingFields 返回缺少的必需字段名。
func MissingFields(s string) []string {
	m := ParseCookie(s)
	var out []string
	for _, k := range RequiredFields {
		if m[k] == "" {
			out = append(out, k)
		}
	}
	return out
}

// LoadCookie 返回 (cookie 值, 来源描述)。来源描述不含 Cookie 内容。
func LoadCookie(cliPath string) (string, string) {
	if v := Env(EnvCookieValue); v != "" && strings.TrimSpace(cliPath) == "" {
		return v, "env " + EnvCookieValue
	}
	path := CookieFile(cliPath)
	b, err := os.ReadFile(path)
	if err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			return v, path
		}
	}
	return "", path
}

// SaveCookie 校验并写入登录态文件，权限 0600，目录 0700。
func SaveCookie(value, path string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("empty cookie")
	}
	m := ParseCookie(value)
	for _, k := range RequiredFields {
		if m[k] == "" {
			return "", fmt.Errorf("cookie missing %s", k)
		}
	}
	if m["hy_source"] == "" {
		value += "; hy_source=web"
	}
	if path == "" {
		path = CookieFile("")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return "", err
	}
	return path, nil
}
