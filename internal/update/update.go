// Package update 用 GitHub API 查最新 release，并按当前平台挑选资产下载。
// 任何失败都静默处理：查不到、没新版、网络错、资产缺失都不影响主流程。
package update

import (
	"crypto/sha256"
	"encoding/hex"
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
	"wxdl/internal/progress"
)

const (
	Repo        = "GooseHost/wxdl"
	checkLimit  = 3 * time.Second
	maxAssetLen = 64 << 20
	// ProxyPrefix 是 GitHub 文件加速的拼接前缀，后面直接跟完整的 GitHub 链接，
	// 原始链接的查询参数会原样保留。
	ProxyPrefix = "https://gh.gh-proxy.cn/github/"
)

const officialAPI = "https://api.github.com/repos/" + Repo + "/releases/latest"

// API 是最新版查询地址，默认经 GitHub 文件加速的 API 通道；
// 可用 WXDL_UPDATE_API 覆盖（自建代理/本地验证）。
var API = ProxyPrefix + officialAPI

const defaultAPI = ProxyPrefix + officialAPI

// ProxyURL 把 GitHub 官方链接改写成加速地址；其它地址（自建代理、本地验证）原样返回。
func ProxyURL(raw string) string {
	if strings.HasPrefix(raw, ProxyPrefix) {
		return raw
	}
	if strings.HasPrefix(raw, "https://github.com/") || strings.HasPrefix(raw, "https://api.github.com/") {
		return ProxyPrefix + raw
	}
	return raw
}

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

// Info 是一次可用的更新；URL 是资产下载地址，ChecksumsURL 是 release 附带的校验清单。
type Info struct {
	Version      string
	Current      string
	Asset        string
	URL          string
	ChecksumsURL string
}

// Result 是一次下载安装的结果。Installed 表示已经替换掉当前可执行文件，
// 下次启动即生效；false 表示只保留了下载文件，需要用户手动替换。
type Result struct {
	Path      string
	OK        bool
	Installed bool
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

// releaseResult.failed 只表示 HTTP/解析层失败，用于决定要不要回退到官方地址；
// 「无新版」与「缺本平台资产」都不算失败。
type releaseResult struct {
	info     Info
	ok       bool
	upToDate bool
	failed   bool
}

func checkWith(client *http.Client) (Info, bool, bool) {
	// dev 构建没有版本号可比，直接静默，不发无意义的 API 请求。
	if !IsReleaseVersion() {
		return Info{}, false, false
	}
	r := fetchRelease(client, API)
	// 仅在默认加速地址本身不可用时回退官方，用户自定义的地址不绕开。
	if r.failed && API == defaultAPI {
		r = fetchRelease(client, officialAPI)
	}
	return r.info, r.ok, r.upToDate
}

func fetchRelease(client *http.Client, api string) releaseResult {
	req, err := http.NewRequest(http.MethodGet, api, nil)
	if err != nil {
		return releaseResult{failed: true}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "wxdl/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		return releaseResult{failed: true}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return releaseResult{failed: true}
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return releaseResult{failed: true}
	}
	if !Newer(rel.TagName, Version) {
		return releaseResult{upToDate: true}
	}
	want := AssetName()
	var info Info
	for _, a := range rel.Assets {
		if !strings.HasPrefix(a.URL, "http://") && !strings.HasPrefix(a.URL, "https://") {
			continue
		}
		if a.Name == "checksums.txt" {
			info.ChecksumsURL = ProxyURL(a.URL)
			continue
		}
		if a.Name == want {
			info.Version = strings.TrimPrefix(rel.TagName, "v")
			info.Current = Version
			info.Asset = a.Name
			info.URL = ProxyURL(a.URL)
		}
	}
	if info.URL == "" {
		return releaseResult{}
	}
	return releaseResult{info: info, ok: true}
}

// PromptText 是「发现新版」时的询问文案，交互模式与 --new 共用。
func PromptText(info Info) string {
	return fmt.Sprintf("wxdl %s available (current %s), download? [y/N] : ", info.Version, info.Current)
}

// HandleAnswer 处理用户输入：y/yes 下载并安装，其它忽略，q 表示退出交互。
// download 可注入，便于测试；下载期间用共用进度动画显示 /-\| 与 MiB。
// 询问之外的所有失败都只给简短提示。
func HandleAnswer(ans string, out io.Writer, info Info, download func(Info, func(int64, int64)) Result) (quit bool) {
	ans = strings.TrimSpace(ans)
	switch strings.ToLower(ans) {
	case "q":
		return true
	case "y", "yes":
	default:
		return false
	}
	sp := progress.New(out, progress.IsTerminal(out))
	sp.Start()
	res := download(info, sp.On)
	sp.Finish()
	if !res.OK {
		fmt.Fprintln(out, "> download failed")
		return false
	}
	fmt.Fprintln(out, "> saved "+res.Path)
	if res.Installed {
		fmt.Fprintln(out, "> updated to "+info.Version+", restart wxdl to use it")
	} else {
		fmt.Fprintln(out, "> could not replace running exe, replace it manually and restart")
	}
	return false
}

// Download 下载新版本、校验完整性与 sha256，然后替换当前可执行文件。
// onProgress 为 nil 时不回调；替换失败时仍保留下载文件供手动替换。
func Download(info Info, onProgress func(int64, int64)) Result {
	exe, err := os.Executable()
	if err != nil {
		return Result{}
	}
	return downloadTo(info, exe, onProgress)
}

// countingReader 每读到一块就回调 (已下载字节, 总字节；未知为 -1)。
type countingReader struct {
	r     io.Reader
	got   int64
	total int64
	cb    func(int64, int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.got += int64(n)
		if c.cb != nil {
			c.cb(c.got, c.total)
		}
	}
	return n, err
}

// fetchAsset 把资产流式写入 f，返回实收字节数与 Content-Length（未知为 -1）。
// 多读一个字节，用来识别「恰好被上限截断」的情况。
func fetchAsset(client *http.Client, urlStr string, f *os.File, onProgress func(int64, int64)) (int64, int64, error) {
	req, err := http.NewRequest(http.MethodGet, urlStr, nil)
	if err != nil {
		return 0, -1, err
	}
	req.Header.Set("User-Agent", "wxdl/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		return 0, -1, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, -1, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	declared := int64(-1)
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if n, e := strconv.ParseInt(cl, 10, 64); e == nil {
			declared = n
		}
	}
	if declared > maxAssetLen {
		return 0, declared, fmt.Errorf("asset too large: %d", declared)
	}
	src := &countingReader{
		r:     io.LimitReader(resp.Body, maxAssetLen+1),
		total: declared,
		cb:    onProgress,
	}
	n, err := io.Copy(f, src)
	return n, declared, err
}

// downloadTo 把 exe 参数抽出来，便于在临时目录里验证整条安装链路而不动测试进程自身。
func downloadTo(info Info, exe string, onProgress func(int64, int64), clients ...*http.Client) Result {
	dir := filepath.Dir(exe)
	base := filepath.Base(exe)
	f, err := os.CreateTemp(dir, base+".part-*")
	if err != nil {
		return Result{}
	}
	tmp := f.Name()
	defer os.Remove(tmp)

	client := netutil.NewClient(0, false)
	if len(clients) > 0 && clients[0] != nil {
		client = clients[0]
	}
	n, declared, err := fetchAsset(client, info.URL, f, onProgress)
	valid := func() bool {
		return err == nil && n > 0 && n <= maxAssetLen &&
			(declared < 0 || n == declared) && looksLikeExecutable(tmp)
	}
	// 加速域名不可用时剥掉前缀直连官方，再给一次机会；重试不回调进度，避免进度倒退。
	if !valid() && strings.HasPrefix(info.URL, ProxyPrefix) {
		if e := f.Truncate(0); e == nil {
			if _, e := f.Seek(0, io.SeekStart); e == nil {
				n, declared, err = fetchAsset(client, strings.TrimPrefix(info.URL, ProxyPrefix), f, nil)
			}
		}
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil || !valid() {
		return Result{}
	}
	if info.ChecksumsURL != "" && !checksumMatches(client, info.ChecksumsURL, info.Asset, tmp) {
		return Result{}
	}
	return install(tmp, exe, info.Asset)
}

// looksLikeExecutable 挡住「HTTP 200 但返回 HTML 错误页」这种情况。
func looksLikeExecutable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [4]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		return false
	}
	switch runtime.GOOS {
	case "windows":
		return head[0] == 'M' && head[1] == 'Z'
	case "darwin":
		// Mach-O 魔数（含 64 位及字节序反转的变体）
		return string(head[:]) == "\xfe\xed\xfa\xcf" || string(head[:]) == "\xcf\xfa\xed\xfe" ||
			string(head[:]) == "\xce\xfa\xed\xfe" || string(head[:]) == "\xfe\xed\xfa\xce"
	default:
		return string(head[:]) == "\x7fELF"
	}
}

func fetchChecksums(client *http.Client, url string) ([]byte, bool) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("User-Agent", "wxdl/"+Version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return body, err == nil
}

// checksumMatches 用 release 附带的 checksums.txt 校验下载文件；没有对应行时视为通过。
func checksumMatches(client *http.Client, url, asset, path string) bool {
	body, ok := fetchChecksums(client, url)
	if !ok && strings.HasPrefix(url, ProxyPrefix) {
		body, ok = fetchChecksums(client, strings.TrimPrefix(url, ProxyPrefix))
	}
	if !ok {
		return false
	}
	var want string
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[len(fields)-1] == asset && len(fields[0]) == 64 {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return true // 清单里没有该资产，不强行要求
	}
	got, err := fileSHA256(path)
	return err == nil && got == want
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// install 把校验过的临时文件替换成当前可执行文件。
// Unix 直接覆盖；Windows 运行中的 exe 不能直接覆盖，先改名 .old 再放入新文件，
// 任何一步失败都回滚，并把下载文件保留下来供手动替换。
func install(tmp, exe, asset string) Result {
	if err := os.Rename(tmp, exe); err == nil {
		return Result{Path: exe, OK: true, Installed: true}
	}
	old := exe + ".old"
	os.Remove(old) // 清掉上一轮可能残留的备份，忽略失败
	if err := os.Rename(exe, old); err != nil {
		return keepAsAsset(tmp, filepath.Dir(tmp), asset)
	}
	if err := os.Rename(tmp, exe); err != nil {
		os.Rename(old, exe) // 回滚，别让用户连旧版都没了
		return keepAsAsset(tmp, filepath.Dir(tmp), asset)
	}
	os.Remove(old) // Windows 上可能删不掉运行中的旧文件，忽略
	return Result{Path: exe, OK: true, Installed: true}
}

func keepAsAsset(tmp, dir, asset string) Result {
	dst := filepath.Join(dir, filepath.Base(asset))
	if err := os.Rename(tmp, dst); err != nil {
		return Result{}
	}
	return Result{Path: dst, OK: true, Installed: false}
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
