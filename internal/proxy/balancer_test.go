package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"prerender-shield/internal/config"
)

func TestBalancerStrategies(t *testing.T) {
	strategy := config.ProxyConfig{TargetURL: "http://a", Backends: []string{"http://a", "http://b", "http://c"}, Strategy: "round_robin"}
	b := NewBalancer(strategy)
	seen := map[string]int{}
	for i := 0; i < 6; i++ {
		u, rel := b.Pick("1.2.3.4")
		seen[u]++
		rel()
	}
	if len(seen) != 3 || seen["http://a"] != 2 || seen["http://b"] != 2 || seen["http://c"] != 2 {
		t.Fatalf("round robin distribution wrong: %v", seen)
	}
	// ip_hash 稳定
	bh := NewBalancer(config.ProxyConfig{Backends: []string{"http://a", "http://b"}, Strategy: "ip_hash"})
	u1, _ := bh.Pick("9.9.9.9")
	u2, _ := bh.Pick("9.9.9.9")
	if u1 != u2 || u1 == "" {
		t.Fatalf("ip_hash not sticky: %s vs %s", u1, u2)
	}
}

func TestBalancerHealthCheck(t *testing.T) {
	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer healthy.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer bad.Close()
	b := NewBalancer(config.ProxyConfig{
		Backends:    []string{healthy.URL, bad.URL},
		HealthCheck: config.UpstreamHealthCheckConfig{Enabled: true, Path: "/health", IntervalSec: 10, TimeoutSec: 2, Failures: 1, Successes: 1},
	})
	b.checkOnce()
	time.Sleep(300 * time.Millisecond)
	healthyURLs := b.HealthyURLs()
	if len(healthyURLs) != 1 || healthyURLs[0] != healthy.URL {
		t.Fatalf("unhealthy backend not evicted: %v", healthyURLs)
	}
	// 全部不可用时返回空
	b2 := NewBalancer(config.ProxyConfig{Backends: []string{bad.URL}, HealthCheck: config.UpstreamHealthCheckConfig{Enabled: true, TimeoutSec: 1, Failures: 1}})
	b2.checkOnce()
	time.Sleep(200 * time.Millisecond)
	if u, _ := b2.Pick("1.1.1.1"); u != "" {
		t.Fatalf("expected no healthy backend, got %q", u)
	}
	snap := b.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot len=%d", len(snap))
	}
}
