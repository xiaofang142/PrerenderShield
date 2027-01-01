// Package screen 为 WAF 流量监控大屏与 WAF 态势大屏提供实时指标采集与聚合服务。
//
// 数据链路：
//  1. 站点请求经 ScreenMetricsMiddleware 进入 Tracker.Record —— 同步写入进程内
//     秒级环形缓冲（实时 QPS / 实时流量），并异步投递到持久化通道；
//  2. 后台 worker 将事件按小时聚合写入 Redis（waf:screen:hourly:<unix_hour>），
//     HyperLogLog 记录每小时独立 IP（waf:screen:ips:<unix_hour>），拦截事件写入
//     全局攻击列表（waf:screen:attacks），供大屏读取；
//  3. 攻击事件的 GeoIP 解析采用「缓存命中立即返回 + 未命中后台异步解析」，避免
//     大屏轮询阻塞在外部 GeoIP 接口上。
package screen

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"

	"prerender-shield/internal/services"
)

const (
	maxGeoCache = 4096
	// KeyHourlyPrefix 每小时聚合统计 hash：total / blocked / bytes
	KeyHourlyPrefix = "waf:screen:hourly:"
	// KeyIPsPrefix 每小时独立 IP HyperLogLog
	KeyIPsPrefix = "waf:screen:ips:"
	// KeyAttacks 全局拦截事件列表（最新在前，最多保留 1000 条）
	KeyAttacks = "waf:screen:attacks"
	// KeyGlobalTotal 累计请求数
	KeyGlobalTotal = "waf:screen:global:total"
	// KeyGlobalBlocked 累计拦截数
	KeyGlobalBlocked = "waf:screen:global:blocked"

	// LegacyHourlyPrefix 旧版 WAF 小时统计（仅 total / blocked），作为历史数据回退
	LegacyHourlyPrefix = "waf:stats:hourly:"
	// LegacyGlobalBlocked 旧版全局拦截计数
	LegacyGlobalBlocked = "waf:stats:global:blocked"

	maxAttackRecords = 1000
	ringRetention    = 10 * time.Minute
	bucketTTL        = 8 * 24 * time.Hour
)

// RequestEvent 站点请求事件（由采集中间件构造）
type RequestEvent struct {
	SiteID    string
	IP        string
	Method    string
	Path      string
	UserAgent string
	Status    int
	Bytes     int64
	Blocked   bool
	RuleID    string
	Reason    string
	Time      time.Time
}

// AttackRecord 全局拦截事件（实际落盘到 Redis 列表）
type AttackRecord struct {
	ID          string    `json:"id"`
	SiteID      string    `json:"site_id"`
	IP          string    `json:"ip"`
	Country     string    `json:"country,omitempty"`
	CountryCode string    `json:"country_code,omitempty"`
	City        string    `json:"city,omitempty"`
	Method      string    `json:"method"`
	Path        string    `json:"path"`
	UserAgent   string    `json:"user_agent,omitempty"`
	RuleID      string    `json:"rule_id"`
	Reason      string    `json:"reason"`
	AttackType  string    `json:"attack_type"`
	Time        time.Time `json:"time"`
}

// RealtimePoint 秒级实时数据点
type RealtimePoint struct {
	Timestamp int64   `json:"timestamp"`
	Time      string  `json:"time"`
	QPS       float64 `json:"qps"`
	Bytes     float64 `json:"bytes"`
	Requests  int64   `json:"requests"`
	Blocked   int64   `json:"blocked"`
}

// RealtimeSnapshot 实时快照
type RealtimeSnapshot struct {
	QPS       float64         `json:"qps"`
	Bandwidth float64         `json:"bandwidth"`
	Points    []RealtimePoint `json:"points"`
}

type secondBucket struct {
	requests int64
	blocked  int64
	bytes    int64
}

type geoEntry struct {
	country string
	code    string
	city    string
	lat     float64
	lng     float64
	fetched bool
	at      time.Time
}

// GeoResolver 地理位置解析接口（*services.GeoIPService 满足）
type GeoResolver interface {
	GetLocation(ip string) (*services.GeoLocation, error)
}

// Tracker 实时指标采集器
type Tracker struct {
	mu      sync.RWMutex
	buckets map[int64]*secondBucket

	redisMu sync.RWMutex
	raw     *redis.Client
	geo     GeoResolver
	geoLoc  func() *services.GeoLocation

	geoMu    sync.Mutex
	geoCache map[string]geoEntry
	geoSem   chan struct{}

	ch            chan RequestEvent
	workerStarted bool
	now           func() time.Time
}

// Default 全局默认采集器：中间件写入、服务读取共用同一实例
var Default = NewTracker()

// NewTracker 创建采集器
func NewTracker() *Tracker {
	return &Tracker{
		buckets:  make(map[int64]*secondBucket),
		geoCache: make(map[string]geoEntry),
		geoSem:   make(chan struct{}, 8),
		ch:       make(chan RequestEvent, 4096),
		now:      time.Now,
	}
}

// Configure 注入 Redis 与 GeoIP 解析器（由 DI 容器在启动时调用）
func (t *Tracker) Configure(raw *redis.Client, resolver GeoResolver) {
	t.redisMu.Lock()
	t.raw = raw
	t.geo = resolver
	if loc, ok := resolver.(interface{ GetServerLocation() *services.GeoLocation }); ok {
		t.geoLoc = loc.GetServerLocation
	}
	t.redisMu.Unlock()

	if raw != nil && !t.workerStarted {
		t.workerStarted = true
		go t.worker()
	}
}

// Reset 清空内存状态（测试辅助）
func (t *Tracker) Reset() {
	t.mu.Lock()
	t.buckets = make(map[int64]*secondBucket)
	t.mu.Unlock()
	t.geoMu.Lock()
	t.geoCache = make(map[string]geoEntry)
	t.geoMu.Unlock()
}

// Record 记录一次请求。内存更新同步完成，Redis 持久化异步执行（不阻塞请求）。
func (t *Tracker) Record(ev RequestEvent) {
	now := t.now()
	if ev.Time.IsZero() {
		ev.Time = now
	}
	sec := ev.Time.Unix()

	t.mu.Lock()
	b := t.buckets[sec]
	if b == nil {
		b = &secondBucket{}
		t.buckets[sec] = b
	}
	b.requests++
	if ev.Blocked {
		b.blocked++
	}
	if ev.Bytes > 0 {
		b.bytes += ev.Bytes
	}
	// 周期性清理过期桶，防止长时间运行内存增长
	if len(t.buckets) > 7200 {
		cutoff := now.Add(-ringRetention).Unix()
		for k := range t.buckets {
			if k < cutoff {
				delete(t.buckets, k)
			}
		}
	}
	t.mu.Unlock()

	t.redisMu.RLock()
	hasRedis := t.raw != nil
	t.redisMu.RUnlock()
	if !hasRedis {
		return
	}
	select {
	case t.ch <- ev:
	default:
		// 通道满时丢弃持久化事件，避免阻塞线上请求；实时内存指标仍已记录
	}
}

// Snapshot 返回最近 window 秒的实时序列（按秒，补齐无请求的秒为 0）
func (t *Tracker) Snapshot(window int) RealtimeSnapshot {
	if window <= 0 {
		window = 60
	}
	if window > 600 {
		window = 600
	}
	now := t.now()
	endSec := now.Unix()
	startSec := endSec - int64(window) + 1

	t.mu.RLock()
	points := make([]RealtimePoint, 0, window)
	var lastQPS, lastBytes float64
	for sec := startSec; sec <= endSec; sec++ {
		p := RealtimePoint{Timestamp: sec, Time: time.Unix(sec, 0).Format("15:04:05")}
		if b := t.buckets[sec]; b != nil {
			p.Requests = b.requests
			p.Blocked = b.blocked
			p.QPS = float64(b.requests)
			p.Bytes = float64(b.bytes)
		}
		points = append(points, p)
	}
	t.mu.RUnlock()

	// 当前 QPS/带宽：优先取当前秒，若当前秒尚无数据则取上一秒
	if len(points) > 0 {
		cur := points[len(points)-1]
		lastQPS = cur.QPS
		lastBytes = cur.Bytes
		if cur.Requests == 0 && len(points) > 1 {
			prev := points[len(points)-2]
			lastQPS = prev.QPS
			lastBytes = prev.Bytes
		}
	}
	return RealtimeSnapshot{QPS: lastQPS, Bandwidth: lastBytes, Points: points}
}

// IsPrivateIP 判断是否为内网/回环地址
func IsPrivateIP(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return true
	}
	if parsed.IsLoopback() || parsed.IsPrivate() || parsed.IsUnspecified() || parsed.IsLinkLocalUnicast() || parsed.IsLinkLocalMulticast() {
		return true
	}
	return false
}

// LookupGeo 查询 IP 地理位置：命中缓存立即返回；未命中触发异步解析并返回零值。
func (t *Tracker) LookupGeo(ip string) (country, code, city string, lat, lng float64) {
	if ip == "" {
		return "", "", "", 0, 0
	}
	if IsPrivateIP(ip) {
		// 内网/回环地址统一视为本地攻击源，不触发外部查询；
		// 服务器位置（geoLoc）仅用于攻击地图目标点，避免把本机流量误判为服务器所在国
		return "Local", "Local", "Local", 0, 0
	}

	now := t.now()
	t.geoMu.Lock()
	entry, ok := t.geoCache[ip]
	if ok && (entry.fetched || now.Sub(entry.at) < 2*time.Minute) {
		t.geoMu.Unlock()
		if entry.fetched {
			return entry.country, entry.code, entry.city, entry.lat, entry.lng
		}
		return "", "", "", 0, 0
	}
	t.geoMu.Unlock()

	t.redisMu.RLock()
	resolver := t.geo
	t.redisMu.RUnlock()
	if resolver == nil {
		return "", "", "", 0, 0
	}

	// 标记占位，防止同一 IP 并发重复查询
	t.geoMu.Lock()
	t.setGeoLocked(ip, geoEntry{at: now})
	t.geoMu.Unlock()

	select {
	case t.geoSem <- struct{}{}:
		go func() {
			defer func() { <-t.geoSem }()
			loc, err := resolver.GetLocation(ip)
			if err != nil || loc == nil || loc.Country == "Local" {
				t.geoMu.Lock()
				t.setGeoLocked(ip, geoEntry{fetched: false, at: time.Now()})
				t.geoMu.Unlock()
				return
			}
			t.geoMu.Lock()
			t.setGeoLocked(ip, geoEntry{
				country: loc.Country,
				code:    loc.CountryCode,
				city:    loc.City,
				lat:     loc.Latitude,
				lng:     loc.Longitude,
				fetched: true,
				at:      time.Now(),
			})
			t.geoMu.Unlock()
		}()
	default:
		// 并发解析已满，下次轮询再试
		t.geoMu.Lock()
		delete(t.geoCache, ip)
		t.geoMu.Unlock()
	}
	return "", "", "", 0, 0
}

// setGeoLocked 写入地理缓存并限制容量（调用方必须持有 geoMu）。
// 攻击源 IP 数量理论上无上限，缓存达到阈值时批量淘汰约 1/8 最旧条目，避免长期运行内存增长。
func (t *Tracker) setGeoLocked(ip string, e geoEntry) {
	if _, exists := t.geoCache[ip]; !exists && len(t.geoCache) >= maxGeoCache {
		evict := maxGeoCache / 8
		for k := range t.geoCache {
			delete(t.geoCache, k)
			evict--
			if evict <= 0 {
				break
			}
		}
	}
	t.geoCache[ip] = e
}

// ServerLocation 返回服务器所在位置（用于攻击地图目标点）
func (t *Tracker) ServerLocation() *services.GeoLocation {
	t.redisMu.RLock()
	locFn := t.geoLoc
	t.redisMu.RUnlock()
	if locFn != nil {
		if loc := locFn(); loc != nil && loc.Latitude != 0 && loc.Longitude != 0 {
			return loc
		}
	}
	return nil
}

// worker 异步持久化：按 250ms 批量刷写 Redis
func (t *Tracker) worker() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	pending := make([]RequestEvent, 0, 256)
	flush := func() {
		if len(pending) == 0 {
			return
		}
		t.flushRedis(pending)
		pending = pending[:0]
	}
	for {
		select {
		case ev := <-t.ch:
			pending = append(pending, ev)
			if len(pending) >= 512 {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

type hourAggregate struct {
	total   int64
	blocked int64
	bytes   int64
	ips     map[string]struct{}
}

// flushRedis 将一批事件写入 Redis
func (t *Tracker) flushRedis(batch []RequestEvent) {
	t.redisMu.RLock()
	raw := t.raw
	t.redisMu.RUnlock()
	if raw == nil || len(batch) == 0 {
		return
	}
	ctx := context.Background()
	aggs := make(map[int64]*hourAggregate)
	attacks := make([]AttackRecord, 0)
	var totalDelta, blockedDelta int64

	for _, ev := range batch {
		ts := ev.Time
		if ts.IsZero() {
			ts = time.Now()
		}
		hour := hourFloor(ts).Unix()
		agg := aggs[hour]
		if agg == nil {
			agg = &hourAggregate{ips: make(map[string]struct{})}
			aggs[hour] = agg
		}
		agg.total++
		totalDelta++
		if ev.Bytes > 0 {
			agg.bytes += ev.Bytes
		}
		if ev.IP != "" {
			agg.ips[ev.IP] = struct{}{}
		}
		if ev.Blocked {
			agg.blocked++
			blockedDelta++
			attacks = append(attacks, AttackRecord{
				ID:         fmt.Sprintf("%d-%s", ts.UnixNano(), ev.IP),
				SiteID:     ev.SiteID,
				IP:         ev.IP,
				Method:     ev.Method,
				Path:       ev.Path,
				UserAgent:  ev.UserAgent,
				RuleID:     ev.RuleID,
				Reason:     ev.Reason,
				AttackType: ClassifyAttack(ev.RuleID, ev.Reason),
				Time:       ts,
			})
		}
	}

	pipe := raw.Pipeline()
	for hour, agg := range aggs {
		hkey := fmt.Sprintf("%s%d", KeyHourlyPrefix, hour)
		pipe.HIncrBy(ctx, hkey, "total", agg.total)
		if agg.blocked > 0 {
			pipe.HIncrBy(ctx, hkey, "blocked", agg.blocked)
		}
		if agg.bytes > 0 {
			pipe.HIncrBy(ctx, hkey, "bytes", agg.bytes)
		}
		pipe.Expire(ctx, hkey, bucketTTL)
		if len(agg.ips) > 0 {
			members := make([]interface{}, 0, len(agg.ips))
			for ip := range agg.ips {
				members = append(members, ip)
			}
			ikey := fmt.Sprintf("%s%d", KeyIPsPrefix, hour)
			pipe.PFAdd(ctx, ikey, members...)
			pipe.Expire(ctx, ikey, bucketTTL)
		}
	}
	if totalDelta > 0 {
		pipe.IncrBy(ctx, KeyGlobalTotal, totalDelta)
	}
	if blockedDelta > 0 {
		pipe.IncrBy(ctx, KeyGlobalBlocked, blockedDelta)
	}
	// 攻击事件按时间顺序逐条 LPUSH：后推入的最新事件位于列表头部
	for i := 0; i < len(attacks); i++ {
		data, err := json.Marshal(attacks[i])
		if err != nil {
			continue
		}
		pipe.LPush(ctx, KeyAttacks, data)
		pipe.LTrim(ctx, KeyAttacks, 0, maxAttackRecords-1)
	}
	_, _ = pipe.Exec(ctx)
}

// ClassifyAttack 按 RuleID/Reason 归类攻击类型（前端按 key 做多语言展示）
func ClassifyAttack(ruleID, reason string) string {
	s := ruleID + " " + reason
	// 注意顺序：先匹配具体类型，再匹配宽泛类型
	switch {
	case containsAny(s, "sql", "sqli", "union select"):
		return "sql"
	case containsAny(s, "xss", "script"):
		return "xss"
	case containsAny(s, "rate_limit", "ratelimit", "rate limit", "cc_protection", "cc-rule", "cc ", "frequency", "too many"):
		return "cc"
	case containsAny(s, "blacklist", "threat_intel", "threatintel", "malicious_ip"):
		return "blacklist"
	case containsAny(s, "geoip", "country"):
		return "geoip"
	case containsAny(s, "traversal", "path_traversal", "directory"):
		return "traversal"
	case containsAny(s, "command", "rce", "injection"):
		return "injection"
	case containsAny(s, "xxe", "xml"):
		return "xxe"
	case containsAny(s, "scanner", "user_agent", "ua-", "bad bot"):
		return "scanner"
	case containsAny(s, "custom", "custom_rule"):
		return "custom"
	default:
		return "other"
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if len(sub) > 0 && len(s) >= len(sub) && indexFold(s, sub) >= 0 {
			return true
		}
	}
	return false
}

// indexFold 不区分大小写的子串查找
func indexFold(s, sub string) int {
	n, m := len(s), len(sub)
	if m == 0 {
		return 0
	}
	for i := 0; i+m <= n; i++ {
		match := true
		for j := 0; j < m; j++ {
			a, b := s[i+j], sub[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
