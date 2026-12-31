package ddos

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGetIPPrefix_IPv6Slash64(t *testing.T) {
	cases := map[string]string{
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::1": "2001:db8:1:2::/64",
		"::1":                  "::/64",
		"fe80::1":              "fe80::/64",
	}
	for ip, want := range cases {
		if got := getIPPrefix(ip); got != want {
			t.Errorf("getIPPrefix(%q) = %q, want %q", ip, got, want)
		}
	}
	// IPv4 行为保持不变
	if got := getIPPrefix("192.168.1.77"); got != "192.168.1.0/24" {
		t.Errorf("IPv4 prefix changed: %q", got)
	}
}

func TestIPTracker_IPv6Requests(t *testing.T) {
	tr := NewIPTracker()
	ip := "2001:db8:1:2::abcd"
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Forwarded-For", ip)
		tr.RecordRequest(ip, req)
	}
	if got := tr.GetRequestCount(ip, time.Minute); got != 3 {
		t.Fatalf("IPv6 request count = %d, want 3", got)
	}
	if rec := tr.GetIPRecord(ip); rec == nil {
		t.Fatal("IPv6 record missing")
	}
}
