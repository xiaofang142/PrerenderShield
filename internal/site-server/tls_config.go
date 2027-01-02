package siteserver

import (
	"crypto/tls"
	"net"
	"net/http"
	"strings"
	"time"

	"prerender-shield/internal/config"
	"prerender-shield/internal/firewall/ja4"
)

// cipherByName IANA 密码套件名 → Go 常量（SL-78）
var cipherByName = map[string]uint16{
	"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256":         tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384":         tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256":       tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384":       tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256":   tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256": tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	"TLS_AES_128_GCM_SHA256":                        tls.TLS_AES_128_GCM_SHA256,
	"TLS_AES_256_GCM_SHA384":                        tls.TLS_AES_256_GCM_SHA384,
	"TLS_CHACHA20_POLY1305_SHA256":                  tls.TLS_CHACHA20_POLY1305_SHA256,
}

// ApplySiteTLS 应用站点级 SSL 合规与 JA4 采集配置（SL-27 / SL-78）
func ApplySiteTLS(site config.SiteConfig, tc *tls.Config) *tls.Config {
	if tc == nil {
		return nil
	}
	switch strings.TrimSpace(site.SSL.MinTLSVersion) {
	case "1.3", "tls1.3", "TLS1.3":
		tc.MinVersion = tls.VersionTLS13
	case "1.1", "tls1.1":
		tc.MinVersion = tls.VersionTLS11
	case "1.0", "tls1.0":
		tc.MinVersion = tls.VersionTLS10
	default:
		if tc.MinVersion == 0 {
			tc.MinVersion = tls.VersionTLS12
		}
	}
	if len(site.SSL.CipherSuites) > 0 {
		var suites []uint16
		for _, name := range site.SSL.CipherSuites {
			if id, ok := cipherByName[strings.ToUpper(strings.TrimSpace(name))]; ok {
				suites = append(suites, id)
			}
		}
		if len(suites) > 0 {
			tc.CipherSuites = suites
		}
	}
	// 记录 ClientHello 指纹，供 WAF 请求侧通过 remote addr 关联 JA4
	tc.GetConfigForClient = func(chi *tls.ClientHelloInfo) (*tls.Config, error) {
		if fp := ja4.FromClientHello(chi); fp != "" && chi.Conn != nil {
			if host, _, err := net.SplitHostPort(chi.Conn.RemoteAddr().String()); err == nil {
				ja4.Remember(host, fp)
			}
		}
		return nil, nil
	}
	return tc
}

// ApplySlowAttackTimeouts 为站点 HTTP 服务设置慢速攻击防护超时（SL-19）
func ApplySlowAttackTimeouts(site config.SiteConfig, srv *http.Server) {
	if srv == nil {
		return
	}
	sa := site.Firewall.SlowAttack
	if !sa.Enabled {
		return
	}
	ht := time.Duration(sa.HeaderTimeoutSec) * time.Second
	if ht <= 0 {
		ht = 10 * time.Second
	}
	rt := time.Duration(sa.ReadTimeoutSec) * time.Second
	if rt <= 0 {
		rt = 30 * time.Second
	}
	srv.ReadHeaderTimeout = ht
	srv.ReadTimeout = rt
	if srv.IdleTimeout == 0 {
		srv.IdleTimeout = 60 * time.Second
	}
}
