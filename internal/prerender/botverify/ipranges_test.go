package botverify

import (
	"net"
	"net/http"
	"net/http/httptest"
	"time"
	"testing"
)

func TestParseIPRangeFile(t *testing.T) {
	data := []byte(`{
		"creationTime": "2026-09-01T14:45:54.000000",
		"prefixes": [
			{"ipv6Prefix": "2001:4860:4801:10::/64"},
			{"ipv4Prefix": "66.249.64.0/27"},
			{"ipv4Prefix": "bad-cidr"},
			{"ipv4Prefix": "  34.100.182.96/28  "}
		]
	}`)
	nets, err := parseIPRangeFile(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(nets) != 3 {
		t.Fatalf("want 3 valid nets (bad one skipped), got %d", len(nets))
	}

	l := &IPRangeList{nets: nets}
	if !l.Contains(net.ParseIP("66.249.64.5")) {
		t.Fatal("66.249.64.5 should match /27")
	}
	if !l.Contains(net.ParseIP("2001:4860:4801:10::1234")) {
		t.Fatal("ipv6 should match")
	}
	if l.Contains(net.ParseIP("8.8.8.8")) {
		t.Fatal("8.8.8.8 must not match")
	}
}

func TestParseIPRangeFile_Empty(t *testing.T) {
	if _, err := parseIPRangeFile([]byte(`{"creationTime":"x","prefixes":[]}`)); err == nil {
		t.Fatal("empty prefixes must error")
	}
	if _, err := parseIPRangeFile([]byte(`not json`)); err == nil {
		t.Fatal("invalid json must error")
	}
}

func TestFetchIPRanges_FromServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"creationTime":"t","prefixes":[{"ipv4Prefix":"157.55.39.0/24"}]}`))
	}))
	defer srv.Close()

	nets, err := fetchIPRanges(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	l := &IPRangeList{nets: nets}
	if !l.Contains(net.ParseIP("157.55.39.77")) {
		t.Fatal("bing range should match")
	}
}

func TestCIDRStore_FetchFailureKeepsOldAndDebounces(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	store := &cidrStore{
		google:       &IPRangeList{source: srv.URL},
		bing:         &IPRangeList{source: srv.URL},
		fetchEnabled: true,
	}
	// 预置旧数据
	store.google.mu.Lock()
	store.google.nets = []*net.IPNet{mustCIDR(t, "66.249.64.0/27")}
	store.google.fetched = nowEarlier(cidrFetchInterval + time.Hour)
	store.google.mu.Unlock()

	store.refreshAll()
	if got := store.google.Len(); got != 1 {
		t.Fatalf("old data must survive fetch failure, got %d", got)
	}
	// 防抖：失败后 fetched 被推进到 interval-1h 前 → 1h 内不再重试
	store.google.mu.RLock()
	since := time.Since(store.google.fetched)
	store.google.mu.RUnlock()
	if since >= cidrFetchInterval {
		t.Fatalf("expected debounce window ~1h, got since=%v", since)
	}

	// 模拟 1h 防抖窗口流逝 + 恢复源 → 刷新成功
	store.google.mu.Lock()
	store.google.fetched = nowEarlier(cidrFetchInterval + time.Hour)
	store.google.mu.Unlock()
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"prefixes":[{"ipv4Prefix":"64.233.160.0/19"}]}`))
	}))
	defer srv2.Close()
	store.google.source = srv2.URL
	store.refreshAll()
	if !store.google.Contains(net.ParseIP("64.233.160.9")) {
		t.Fatal("refreshed data must be active")
	}
}

func TestVerifyCIDR_DisabledFetch(t *testing.T) {
	orig := defaultCIDRStore
	defer func() { defaultCIDRStore = orig }()
	defaultCIDRStore = newDefaultCIDRStore()
	defaultCIDRStore.fetchEnabled = false

	if VerifyCIDR("66.249.64.5") {
		t.Fatal("disabled fetch must never match (falls back to rDNS)")
	}
}

func TestVerifyCIDR_InvalidIP(t *testing.T) {
	if VerifyCIDR("") || VerifyCIDR("not-an-ip") {
		t.Fatal("invalid ip must not match")
	}
}

func TestDefaultCIDRStore_EnvDisabled(t *testing.T) {
	t.Setenv("PRERENDER_BOTVERIFY_CIDR_FETCH", "0")
	s := newDefaultCIDRStore()
	if s.fetchEnabled {
		t.Fatal("env =0 must disable fetch")
	}
}

// ---- helpers ----

func mustCIDR(t *testing.T, cidr string) *net.IPNet {
	t.Helper()
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func nowEarlier(d time.Duration) time.Time { return time.Now().Add(-d) }

