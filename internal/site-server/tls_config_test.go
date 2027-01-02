package siteserver

import (
	"crypto/tls"
	"net/http"
	"testing"
	"time"

	"prerender-shield/internal/config"
)

func TestApplySiteTLS(t *testing.T) {
	site := config.SiteConfig{SSL: config.SiteSSLConfig{MinTLSVersion: "1.3", CipherSuites: []string{"TLS_AES_128_GCM_SHA256", "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256"}}}
	tc := ApplySiteTLS(site, &tls.Config{})
	if tc.MinVersion != tls.VersionTLS13 {
		t.Fatalf("min version = %x", tc.MinVersion)
	}
	if len(tc.CipherSuites) != 2 {
		t.Fatalf("cipher suites = %v", tc.CipherSuites)
	}
	if tc.GetConfigForClient == nil {
		t.Fatal("GetConfigForClient not set for JA4 capture")
	}
	def := ApplySiteTLS(config.SiteConfig{}, &tls.Config{})
	if def.MinVersion != tls.VersionTLS12 {
		t.Fatalf("default min version = %x", def.MinVersion)
	}
}

func TestApplySlowAttackTimeouts(t *testing.T) {
	srv := &http.Server{}
	ApplySlowAttackTimeouts(config.SiteConfig{Firewall: config.FirewallConfig{SlowAttack: config.SlowAttackConfig{Enabled: true, HeaderTimeoutSec: 3, ReadTimeoutSec: 9}}}, srv)
	if srv.ReadHeaderTimeout != 3*time.Second || srv.ReadTimeout != 9*time.Second {
		t.Fatalf("timeouts not applied: %v %v", srv.ReadHeaderTimeout, srv.ReadTimeout)
	}
	srv2 := &http.Server{}
	ApplySlowAttackTimeouts(config.SiteConfig{}, srv2)
	if srv2.ReadHeaderTimeout != 0 {
		t.Fatal("disabled slow attack must not change timeouts")
	}
}
