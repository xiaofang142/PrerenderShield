package ja4

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFromRequestHeaderAndStore(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-JA4", "t13d1516h2_8daaf6152771_b0da82dd1658")
	if got := FromRequest(req); got != "t13d1516h2_8daaf6152771_b0da82dd1658" {
		t.Fatalf("header ja4 = %q", got)
	}
	// 非法头忽略
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.Header.Set("X-JA4", "not-a-ja4")
	if got := FromRequest(req2); got != "" {
		t.Fatalf("invalid header accepted: %q", got)
	}
	Remember("203.0.113.7", "t13d1516h2_8daaf6152771_b0da82dd1658")
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.RemoteAddr = "203.0.113.7:5555"
	if got := FromRequest(req3); got != "t13d1516h2_8daaf6152771_b0da82dd1658" {
		t.Fatalf("remembered ja4 = %q", got)
	}
}

func TestFromClientHelloDeterministic(t *testing.T) {
	info := &tls.ClientHelloInfo{
		ServerName:        "example.com",
		CipherSuites:      []uint16{tls.TLS_AES_128_GCM_SHA256, tls.TLS_AES_256_GCM_SHA384},
		SupportedVersions: []uint16{tls.VersionTLS13},
		SupportedCurves:   []tls.CurveID{tls.X25519},
		SupportedProtos:   []string{"h2"},
	}
	fp1 := FromClientHello(info)
	fp2 := FromClientHello(info)
	if fp1 == "" || fp1 != fp2 {
		t.Fatalf("invalid/indeterministic ja4: %q vs %q", fp1, fp2)
	}
	if !IsValid(fp1) {
		t.Fatalf("ja4 format invalid: %q", fp1)
	}
	if ParseVersion(fp1) != "13" {
		t.Fatalf("version parse = %q", ParseVersion(fp1))
	}
}
