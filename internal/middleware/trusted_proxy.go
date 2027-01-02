package middleware

import (
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

// 可信代理列表（SL-68）：由 bootstrap 根据 server.trusted_proxies 注入。
// 未配置时保持旧行为（信任 X-Forwarded-For / X-Real-IP），配置后仅信任列表内来源，
// 非可信来源的转发头会被清除，避免客户端伪造真实 IP 绕过 WAF。
var (
	trustedMu     sync.RWMutex
	trustedNets   []*net.IPNet
	trustedStrict bool
)

// SetTrustedProxies 解析并设置可信代理 CIDR/IP 列表
func SetTrustedProxies(list []string) {
	trustedMu.Lock()
	defer trustedMu.Unlock()
	trustedNets = nil
	trustedStrict = len(list) > 0
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			if _, n, err := net.ParseCIDR(item); err == nil {
				trustedNets = append(trustedNets, n)
			}
			continue
		}
		if ip := net.ParseIP(item); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			trustedNets = append(trustedNets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
}

func peerIsTrusted(remoteAddr string) bool {
	trustedMu.RLock()
	defer trustedMu.RUnlock()
	if !trustedStrict {
		return true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, n := range trustedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// TrustedProxyMiddleware 在进入 WAF 前处理转发头：
//   - 配置了可信代理且直接对端不可信：清除 X-Forwarded-For / X-Real-IP（防止伪造 IP 绕过黑白名单/限频）；
//   - 对端可信：保留转发头（可进一步开启 gin Engine.SetTrustedProxies 校验）。
func TrustedProxyMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.RemoteAddr != "" && !peerIsTrusted(c.Request.RemoteAddr) {
			c.Request.Header.Del("X-Forwarded-For")
			c.Request.Header.Del("X-Real-IP")
			c.Request.Header.Del("Forwarded")
		}
		c.Next()
	}
}

// ResolveClientIP 供非 gin 场景解析客户端 IP（遵循可信代理配置）
func ResolveClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	if peerIsTrusted(r.RemoteAddr) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			// 从右向左取第一个非可信代理地址
			trustedMu.RLock()
			strict := trustedStrict
			trustedMu.RUnlock()
			if !strict {
				return strings.TrimSpace(parts[0])
			}
			for i := len(parts) - 1; i >= 0; i-- {
				ip := strings.TrimSpace(parts[i])
				if !peerIsTrusted(net.JoinHostPort(ip, "0")) {
					return ip
				}
			}
			return strings.TrimSpace(parts[0])
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			return xri
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}
