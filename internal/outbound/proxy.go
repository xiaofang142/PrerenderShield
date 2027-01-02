// Package outbound 提供统一的出站 HTTP 客户端（SL-91）：
// 当配置 App.OutboundProxy 时，ACME 之外的出站请求（威胁情报、规则包订阅、Webhook、LLM）
// 统一经该代理发出；未配置时等价于 http.DefaultTransport。
package outbound

import (
	"net/http"
	"net/url"
	"sync"
	"time"
)

var (
	mu       sync.RWMutex
	proxyURL *url.URL
)

// Configure 设置出站代理（空字符串=直连；非法 URL 忽略并保持直连）
func Configure(raw string) error {
	mu.Lock()
	defer mu.Unlock()
	raw = trim(raw)
	if raw == "" {
		proxyURL = nil
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	proxyURL = u
	return nil
}

// ProxyURL 返回当前代理 URL（未配置为空串）
func ProxyURL() string {
	mu.RLock()
	defer mu.RUnlock()
	if proxyURL == nil {
		return ""
	}
	return proxyURL.String()
}

func trim(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\n' || s[0] == '\t' || s[0] == '\r') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\n' || s[len(s)-1] == '\t' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

// Transport 返回使用当前代理配置的 Transport
func Transport() *http.Transport {
	mu.RLock()
	p := proxyURL
	mu.RUnlock()
	t := http.DefaultTransport.(*http.Transport).Clone()
	if p != nil {
		t.Proxy = http.ProxyURL(p)
	} else {
		t.Proxy = http.ProxyFromEnvironment
	}
	return t
}

// Client 返回带超时与统一代理的 HTTP 客户端
func Client(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &http.Client{Timeout: timeout, Transport: Transport()}
}
