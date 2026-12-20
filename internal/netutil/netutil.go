// Package netutil 提供全项目共用的 HTTP 客户端。
// 强制 IPv4：某些环境 IPv6 不可达，getaddrinfo 先返回 IPv6
// 会让每个请求先白等一次超时。这里通过自己解析 "ip4" 地址避免。
package netutil

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

var dialer = &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}

func dialIPv4(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip != nil {
		return dialer.DialContext(ctx, "tcp4", addr)
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil {
		return nil, err
	}
	var last error
	for _, ip := range ips {
		c, err := dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port))
		if err == nil {
			return c, nil
		}
		last = err
	}
	if last == nil {
		last = fmt.Errorf("no IPv4 addr: %s", host)
	}
	return nil, last
}

// NewClient 返回共用客户端；noRedirect 时保留 3xx 响应以便读取 Location。
// timeout 为 0 表示不设整体时限（大文件下载用），只限制响应头等待时间，
// 行为更接近「socket 超时」而不是「整个请求必须 N 秒内结束」。
func NewClient(timeout time.Duration, noRedirect bool) *http.Client {
	headerTimeout := timeout
	if headerTimeout <= 0 {
		headerTimeout = 60 * time.Second
	}
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialIPv4,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
		ForceAttemptHTTP2:     true,
	}
	c := &http.Client{Transport: tr}
	if timeout > 0 {
		c.Timeout = timeout
	}
	if noRedirect {
		c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	return c
}

// PostJSON 发一个 JSON POST 并解析 JSON 响应。
func PostJSON(client *http.Client, url string, payload interface{}, headers map[string]string) (map[string]any, *http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		preview := strings.TrimSpace(string(raw))
		if len(preview) > 200 {
			preview = preview[:200]
		}
		return nil, resp, fmt.Errorf("not JSON (HTTP %d): %s", resp.StatusCode, preview)
	}
	return out, resp, nil
}
