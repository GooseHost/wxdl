// Package update 用 GitHub API 查最新 release，并按当前平台挑选资产下载。
// 任何失败都静默处理：查不到、没新版、网络错、资产缺失都不影响主流程。
package update

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"wxdl/internal/netutil"
)

const (
	Repo        = "GooseHost/wxdl"
	checkLimit  = 3 * time.Second
	maxAssetLen = 64 << 20
)

// API 是最新版查询地址；可用 WXDL_UPDATE_API 覆盖（自建代理/本地验证）。
var API = "https://api.github.com/repos/" + Repo + "/releases/latest"

func init() {
	if v := os.Getenv("WXDL_UPDATE_API"); strings.HasPrefix(v, "http") {
		API = v
	}
}

// Version 由 release workflow 从 tag 注入：
//   -ldflags "-X wxdl/internal/update.Version=<tag 去掉 v>"
// 源码里不放具体版本号，升级时只需打新 tag，不改代码。
// 本地直接 go build / make build 得到 "dev"（非发布版，不参与更新检查）。
var Version = "dev"

// IsReleaseVersion 判断当前二进制是否带有效数字版本号。
func IsReleaseVersion() bool {
	_, ok := parseVer(Version)
	return ok
}

// Info 是一次可用的更新；URL 是浏览器下载地址。
type Info struct {
	Version string
	Current string
	Asset   string
	URL     string
}

// AssetName 与 .github/workflows 里编译产物命名一致。
func AssetName() string {
	name := "wxdl-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// Check 返回可用更新；没有更新或任何失败时 ok=false，不返回错误（静默）。
func Check() (Info, bool) {
	info, ok, _ := CheckDetailed()
	return info, ok
}

// CheckDetailed 多返回一个 upToDate：API 正常返回且确认没有更新版本。
// 供手动检查（wxdl --new）区分「已是最新」和「查询失败」，后者仍然静默。
func CheckDetailed() (Info, bool, bool) {
	return checkWith(netutil.NewClient(checkLimit, false))
}

func checkWith(client *http.Client) (Info, bool, bool) {
	// dev 构建没有版本号可比，直接静默，不发无意义的 API 请求。
	if !IsReleaseVersion() {
		return Info{}, false, false
	}
	req, err := http.NewRequest(http.MethodGet, API, nil)
	if err != nil {
		return Info{}, false, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "wxdl/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		return Info{}, false, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Info{}, false, false
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return Info{}, false, false
	}
	if !Newer(rel.TagName, Version) {
		return Info{}, false, true
	}
	want := AssetName()
	for _, a := range rel.Assets {
		if a.Name == want && strings.HasPrefix(a.URL, "https://") {
			return Info{Version: strings.TrimPrefix(rel.TagName, "v"), Current: Version, Asset: a.Name, URL: a.URL}, true, false
		}
	}
	return Info{}, false, false
}

// PromptText 是「发现新版」时的询问文案，交互模式与 --new 共用。
func PromptText(info Info) string {
	return fmt.Sprintf("wxdl %s available (current %s), download? [y/N] : ", info.Version, info.Current)
}

// HandleAnswer 处理用户输入：y/yes 下载，其它忽略，q 表示退出交互。
// download 可注入，便于测试；询问之外的所有失败都只给一行简短提示。
func HandleAnswer(ans string, out io.Writer, info Info, download func(Info) (string, bool)) (quit bool) {
	ans = strings.TrimSpace(ans)
	switch strings.ToLower(ans) {
	case "q":
		return true
	case "y", "yes":
	default:
		return false
	}
	fmt.Fprintln(out, "> downloading...")
	path, ok := download(info)
	if !ok {
		fmt.Fprintln(out, "> download failed")
		return false
	}
	fmt.Fprintln(out, "> saved "+path)
	return false
}

// Download 把资产下载到可执行文件同目录，返回落盘路径；失败静默。
func Download(info Info) (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	dst := filepath.Join(filepath.Dir(exe), info.Asset)
	tmp := dst + ".part"
	defer os.Remove(tmp)

	req, err := http.NewRequest(http.MethodGet, info.URL, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", "wxdl/"+Version)
	resp, err := netutil.NewClient(0, false).Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	f, err := os.Create(tmp)
	if err != nil {
		return "", false
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxAssetLen))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil || n == 0 {
		return "", false
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", false
	}
	return dst, true
}

// Newer 判断 latest 是否比 current 新，只认 v?A.B[.C] 形式的数字版本号。
func Newer(latest, current string) bool {
	a, okA := parseVer(latest)
	b, okB := parseVer(current)
	if !okA || !okB {
		return false
	}
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func parseVer(s string) ([3]int, bool) {
	var out [3]int
	s = strings.TrimSpace(strings.TrimPrefix(s, "v"))
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// DisplayVersion 用于 version 子命令。
func DisplayVersion() string { return fmt.Sprintf("wxdl %s", Version) }
