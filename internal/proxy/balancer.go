package proxy

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"prerender-shield/internal/config"
)

// Backend 单个上游后端状态
type Backend struct {
	URL        string
	healthy    atomic.Bool
	failures   int
	successes  int
	active     int64
	lastStatus int
}

// Balancer 上游负载均衡与健康检查（SL-60 / SL-61）
type Balancer struct {
	cfg      config.ProxyConfig
	backends []*Backend
	strategy string
	rr       uint64
	mu       sync.Mutex
	client   *http.Client
	stopCh   chan struct{}
	stopOnce sync.Once
	now      func() time.Time
}

// NewBalancer 按配置创建负载均衡器；无多上游时 backends 仅含 TargetURL
func NewBalancer(cfg config.ProxyConfig) *Balancer {
	urls := make([]string, 0, len(cfg.Backends)+1)
	seen := map[string]bool{}
	for _, u := range cfg.Backends {
		u = strings.TrimSpace(u)
		if u != "" && !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	if len(urls) == 0 && strings.TrimSpace(cfg.TargetURL) != "" {
		urls = append(urls, strings.TrimSpace(cfg.TargetURL))
	}
	b := &Balancer{cfg: cfg, strategy: normalizeStrategy(cfg.Strategy), stopCh: make(chan struct{}), now: time.Now}
	for _, u := range urls {
		be := &Backend{URL: u}
		be.healthy.Store(true)
		b.backends = append(b.backends, be)
	}
	timeout := time.Duration(cfg.HealthCheck.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	b.client = &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return b
}

func normalizeStrategy(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "least_conn", "least-connections":
		return "least_conn"
	case "ip_hash", "iphash":
		return "ip_hash"
	default:
		return "round_robin"
	}
}

// URL 单后端直取（兼容旧代码）
func (b *Balancer) URL() string {
	if b == nil || len(b.backends) == 0 {
		return ""
	}
	return b.backends[0].URL
}

// URLs 返回全部后端地址
func (b *Balancer) URLs() []string {
	if b == nil {
		return nil
	}
	out := make([]string, 0, len(b.backends))
	for _, be := range b.backends {
		out = append(out, be.URL)
	}
	return out
}

// HealthyURLs 返回当前健康后端
func (b *Balancer) HealthyURLs() []string {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.backends))
	for _, be := range b.backends {
		if be.healthy.Load() {
			out = append(out, be.URL)
		}
	}
	return out
}

// Pick 按策略选一个健康后端；返回的 release 应在请求完成后调用（least_conn 活跃计数）
func (b *Balancer) Pick(clientIP string) (string, func()) {
	noop := func() {}
	if b == nil || len(b.backends) == 0 {
		return "", noop
	}
	b.mu.Lock()
	healthy := make([]*Backend, 0, len(b.backends))
	for _, be := range b.backends {
		if be.healthy.Load() {
			healthy = append(healthy, be)
		}
	}
	b.mu.Unlock()
	if len(healthy) == 0 {
		return "", noop
	}
	var picked *Backend
	switch b.strategy {
	case "ip_hash":
		h := fnv.New32a()
		_, _ = h.Write([]byte(clientIP))
		picked = healthy[int(h.Sum32())%len(healthy)]
	case "least_conn":
		sort.SliceStable(healthy, func(i, j int) bool {
			return atomic.LoadInt64(&healthy[i].active) < atomic.LoadInt64(&healthy[j].active)
		})
		picked = healthy[0]
	default:
		picked = healthy[int(atomic.AddUint64(&b.rr, 1)-1)%len(healthy)]
	}
	atomic.AddInt64(&picked.active, 1)
	var once sync.Once
	release := func() {
		once.Do(func() { atomic.AddInt64(&picked.active, -1) })
	}
	return picked.URL, release
}

// StartHealthCheck 启动主动健康检查（SL-60）；未启用时为空操作
func (b *Balancer) StartHealthCheck() {
	if b == nil || !b.cfg.HealthCheck.Enabled || len(b.backends) <= 1 && strings.TrimSpace(b.cfg.HealthCheck.Path) == "" && b.cfg.HealthCheck.IntervalSec == 0 {
		// 单后端也可启用健康检查（显式 Enabled）
	}
	if b == nil || !b.cfg.HealthCheck.Enabled {
		return
	}
	interval := time.Duration(b.cfg.HealthCheck.IntervalSec) * time.Second
	if interval <= 0 {
		interval = 10 * time.Second
	}
	go func() {
		b.checkOnce()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-b.stopCh:
				return
			case <-t.C:
				b.checkOnce()
			}
		}
	}()
}

// Stop 停止健康检查
func (b *Balancer) Stop() {
	if b == nil {
		return
	}
	b.stopOnce.Do(func() { close(b.stopCh) })
}

// checkOnce 对所有后端执行一次探测并更新健康状态
func (b *Balancer) checkOnce() {
	if b == nil {
		return
	}
	path := strings.TrimSpace(b.cfg.HealthCheck.Path)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	failNeed := b.cfg.HealthCheck.Failures
	if failNeed <= 0 {
		failNeed = 2
	}
	okNeed := b.cfg.HealthCheck.Successes
	if okNeed <= 0 {
		okNeed = 2
	}
	for _, be := range b.backends {
		go func(be *Backend) {
			url := strings.TrimRight(be.URL, "/") + path
			resp, err := b.client.Get(url)
			ok := false
			status := 0
			if err == nil {
				status = resp.StatusCode
				_ = resp.Body.Close()
				// 401/403/405 视为服务存活（与雷池健康检查口径一致）
				ok = status < 500 || status == 401 || status == 403 || status == 405
			}
			b.mu.Lock()
			be.lastStatus = status
			if ok {
				be.failures = 0
				be.successes++
				if !be.healthy.Load() && be.successes >= okNeed {
					be.healthy.Store(true)
				}
			} else {
				be.successes = 0
				be.failures++
				if be.healthy.Load() && be.failures >= failNeed {
					be.healthy.Store(false)
				}
			}
			b.mu.Unlock()
		}(be)
	}
}

// Snapshot 健康检查诊断快照（测试/管理接口用）
func (b *Balancer) Snapshot() []map[string]interface{} {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]map[string]interface{}, 0, len(b.backends))
	for _, be := range b.backends {
		out = append(out, map[string]interface{}{
			"url": be.URL, "healthy": be.healthy.Load(), "failures": be.failures,
			"successes": be.successes, "active": atomic.LoadInt64(&be.active), "last_status": be.lastStatus,
		})
	}
	return out
}

// String 诊断输出
func (b *Balancer) String() string {
	return fmt.Sprintf("balancer(%s,%v)", b.strategy, b.URLs())
}
