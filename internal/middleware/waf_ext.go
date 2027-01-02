package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"net"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/config"
	"prerender-shield/internal/firewall/accesslist"
	"prerender-shield/internal/firewall/ja4"
	"prerender-shield/internal/firewall/punish"
	"prerender-shield/internal/models"
	"prerender-shield/internal/wafconf"
)

// resolveExtConfig 取站点 WAF 扩展配置：优先 WAF Settings 的 Ext，其次由 YAML 配置合成
func resolveExtConfig(site config.SiteConfig, wafCfg *models.WafConfig) *wafconf.ExtConfig {
	if wafCfg != nil && wafCfg.Ext != nil {
		return wafCfg.Ext
	}
	// YAML 合成（保证无控制台配置时也可用）
	ext := &wafconf.ExtConfig{}
	fw := site.Firewall
	if fw.Semantic.Disabled || strings.EqualFold(fw.Semantic.Mode, "observe") {
		en := !fw.Semantic.Disabled
		ext.Semantic = &wafconf.SemanticConfig{Enabled: &en}
		if strings.EqualFold(fw.Semantic.Mode, "observe") {
			ext.Semantic.Strength = "low"
		}
	}
	if fw.Performance.DetectionLevel != "" {
		ext.Performance = &wafconf.PerformanceConfig{Strength: fw.Performance.DetectionLevel}
	}
	if fw.RulePack.Strict {
		ext.RulePacks = append(ext.RulePacks, wafconf.RulePackRef{Name: "builtin-strict", Enabled: true})
	}
	if len(fw.AdvancedRateLimit) > 0 {
		for _, r := range fw.AdvancedRateLimit {
			ar := wafconf.AdvancedRateRule{
				Name: r.Name, Methods: sliceIf(r.Method), UAKeyword: r.UARegex,
				SessionFrom: r.SessionFrom, SessionKey: r.SessionKey,
				Requests: r.Requests, WindowSec: r.WindowSec, OnlyBanURL: r.OnlyMatchedPath,
				WhitelistIPGroups: r.WhitelistGroups, Enabled: &r.Enabled,
			}
			if r.PathPrefix != "" {
				ar.Paths = []string{regexp.QuoteMeta(r.PathPrefix)}
			}
			ext.RateLimits = append(ext.RateLimits, ar)
		}
	}
	if fw.WaitRoom.Enabled {
		ext.WaitRoom = &wafconf.WaitRoomConfig{Enabled: true, MaxConcurrent: fw.WaitRoom.Capacity, LeaseSec: fw.WaitRoom.HoldSeconds, RetryAfterSec: fw.WaitRoom.HoldSeconds}
	}
	if fw.ErrorLimit.Enabled {
		ext.ErrorRate = &wafconf.ErrorRateConfig{Enabled: true, StatusCodes: fw.ErrorLimit.Statuses, Threshold: fw.ErrorLimit.Threshold, WindowSec: fw.ErrorLimit.WindowSec, BanSec: fw.ErrorLimit.BanSeconds}
	}
	if fw.ReplayGuard.Enabled {
		ext.Replay = &wafconf.ReplayConfig{Enabled: true, Secret: fw.ReplayGuard.Secret, ToleranceSec: fw.ReplayGuard.WindowSec}
	}
	if fw.Challenge.Type != "" || fw.Challenge.Title != "" || len(fw.Challenge.TriggerPaths) > 0 {
		ext.Challenge = &wafconf.ChallengeConfig{Mode: fw.Challenge.Type, Title: fw.Challenge.Title, Message: fw.Challenge.Message}
	}
	return ext
}

func sliceIf(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return []string{s}
}

// extAccessEntries 将 ExtConfig 的访问控制条目转成 accesslist 条目字符串
func extAccessEntries(entries []wafconf.AccessEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		switch strings.ToLower(e.Dimension) {
		case "ip", "cidr":
			out = append(out, strings.TrimSpace(e.Value))
		case "url":
			out = append(out, "url:"+strings.TrimSpace(e.Value))
		case "ip_group":
			out = append(out, "group:"+strings.TrimSpace(e.Value))
		case "ja4":
			out = append(out, "ja4:"+strings.TrimSpace(e.Value))
		case "country":
			out = append(out, "country:"+strings.TrimSpace(e.Value))
		case "asn":
			out = append(out, "asn:"+wafconf.NormalizeASN(e.Value))
		}
	}
	return out
}

// extGroupIndex 合并内置组与站点 IP 组
func extGroupIndex(ext *wafconf.ExtConfig) map[string]accesslist.Group {
	var groups []accesslist.Group
	for name, cidrs := range ext.IPGroups {
		groups = append(groups, accesslist.Group{Name: name, Entries: append([]string(nil), cidrs...)})
	}
	return accesslist.IndexGroups(groups)
}

// resolveASN 通过站点 ASN 前缀映射与 X-Client-ASN 头解析请求 ASN
func resolveASN(r *http.Request, ext *wafconf.ExtConfig, ip string) string {
	if ext != nil {
		for _, p := range ext.ASNPrefixes {
			if wafconf.MatchCIDROrIP(ip, []string{p.CIDR}) {
				return wafconf.NormalizeASN(p.ASN)
			}
		}
	}
	if r != nil {
		if v := strings.TrimSpace(r.Header.Get("X-Client-ASN")); v != "" {
			return wafconf.NormalizeASN(v)
		}
	}
	return ""
}

// buildRequestInfo 组装访问控制匹配信息（含 JA4 / ASN / 国家）
func buildRequestInfo(r *http.Request, site config.SiteConfig, ext *wafconf.ExtConfig, clientIP string, geoIP interface{ LookupCountryISO(string) (string, error) }) accesslist.RequestInfo {
	fp := ja4.FromRequest(r)
	if fp == "" && ext != nil && ext.JA4 != nil {
		fp = ja4.FromRequest(r)
	}
	country := ""
	if geoIP != nil {
		if cc, err := geoIP.LookupCountryISO(clientIP); err == nil {
			country = cc
		}
	}
	ri := accesslist.InfoFromRequest(r, clientIP, fp, country)
	if ext != nil {
		ri.Group = extGroupIndex(ext)
	}
	ri.ASN = resolveASN(r, ext, clientIP)
	_ = fp
	return ri
}

// ja4Blacklisted 判断 JA4 是否命中恶意 JA4 指纹前缀列表
func ja4Blacklisted(fp string, ext *wafconf.ExtConfig) bool {
	if fp == "" || ext == nil || ext.JA4 == nil {
		return false
	}
	low := strings.ToLower(fp)
	for _, p := range ext.JA4.Blacklist {
		p = strings.ToLower(strings.TrimSpace(p))
		if p != "" && strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

// semanticPolicy 返回语义检测是否启用与是否仅观察
func semanticPolicy(ext *wafconf.ExtConfig) (enabled bool, observe bool) {
	enabled, observe = true, false
	if ext == nil || ext.Semantic == nil {
		return
	}
	enabled = wafconf.BoolOr(ext.Semantic.Enabled, true)
	if strings.EqualFold(ext.Semantic.Strength, "low") {
		observe = true
	}
	return
}

// detectionMinSeverity 检测强度档位（SL-10）：low=仅 critical；其余=high+critical
func detectionMinSeverity(ext *wafconf.ExtConfig) string {
	if ext != nil && ext.Performance != nil && strings.EqualFold(ext.Performance.Strength, "low") {
		return "critical"
	}
	return "high"
}

func threatMeetsSeverity(sev, min string) bool {
	if sev == "" {
		return true
	}
	if min == "critical" {
		return sev == "critical"
	}
	return sev == "high" || sev == "critical"
}

// ---------- 条件挑战（SL-22） ----------

// shouldChallenge 判定命中挑战动作的请求是否执行挑战：
//   - 条件挑战规则按顺序匹配，任一 enabled 非 exclude 规则命中 → true；
//   - exclude 规则命中 → false（跳过挑战，回退阻断）；
//   - 未配置条件规则 → true（默认全部挑战）。
func shouldChallenge(r *http.Request, siteID string, ext *wafconf.ExtConfig, clientIP string) bool {
	if ext == nil || len(ext.ConditionalChallenges) == 0 {
		return true
	}
	if extGroupIndexMatchesWhitelist(ext, clientIP) {
		return true
	}
	var matchedPositive, hasPositive bool
	for _, rule := range ext.ConditionalChallenges {
		if rule.Enabled != nil && !*rule.Enabled {
			continue
		}
		ok := conditionalRuleMatches(rule, r, clientIP)
		if rule.Exclude {
			if ok {
				return false
			}
			continue
		}
		hasPositive = true
		if ok {
			matchedPositive = true
			break
		}
	}
	if !hasPositive {
		return true
	}
	return matchedPositive
}

func extGroupIndexMatchesWhitelist(ext *wafconf.ExtConfig, clientIP string) bool {
	if ext.Access == nil {
		return false
	}
	ri := accesslist.RequestInfo{ClientIP: clientIP, Group: extGroupIndex(ext)}
	for _, e := range ext.Access.Whitelist {
		if m, _ := accesslist.Match(strings.Join(extAccessEntries([]wafconf.AccessEntry{e}), ""), ri); m {
			return true
		}
	}
	return false
}

func conditionalRuleMatches(rule wafconf.ConditionalRule, r *http.Request, clientIP string) bool {
	if r == nil {
		return false
	}
	if len(rule.Paths) > 0 {
		hit := false
		for _, p := range rule.Paths {
			if re, err := regexp.Compile(p); err == nil {
				if re.MatchString(r.URL.Path) || strings.HasPrefix(r.URL.Path, strings.TrimSuffix(p, "/*")) {
					hit = true
					break
				}
			}
		}
		if !hit {
			return false
		}
	}
	if len(rule.Methods) > 0 {
		hit := false
		for _, m := range rule.Methods {
			if strings.EqualFold(m, r.Method) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	if rule.UAKeyword != "" && !strings.Contains(strings.ToLower(r.UserAgent()), strings.ToLower(rule.UAKeyword)) {
		return false
	}
	if len(rule.CIDRs) > 0 && !wafconf.MatchCIDROrIP(clientIP, rule.CIDRs) {
		return false
	}
	if cc := strings.ToUpper(strings.TrimSpace(r.Header.Get("X-Country"))); len(rule.Countries) > 0 {
		hit := false
		for _, c := range rule.Countries {
			if strings.EqualFold(c, cc) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// ---------- 高级限频（SL-16） ----------

var advRateMem = &memWindow{counts: map[string]int64{}, until: map[string]time.Time{}}

type memWindow struct {
	mu     sync.Mutex
	counts map[string]int64
	until  map[string]time.Time
}

func (m *memWindow) incr(key string, window time.Duration) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if t, ok := m.until[key]; !ok || now.After(t) {
		m.counts[key] = 0
		m.until[key] = now.Add(window)
	}
	m.counts[key]++
	return m.counts[key]
}

// extRedis 包装 Redis 原子计数（可选，nil 时使用内存计数）
type extRedis struct {
	incr func(key string, window time.Duration) (int64, error)
}

// evalAdvancedRateLimit 核心实现（与 Redis 解耦，便于测试）
func evalAdvancedRateLimit(r *http.Request, siteID string, ext *wafconf.ExtConfig, clientIP string, incr func(key string, window time.Duration) int64) (blocked bool, ruleName string) {
	if ext == nil || len(ext.RateLimits) == 0 || r == nil {
		return false, ""
	}
	groups := extGroupIndex(ext)
	ri := accesslist.RequestInfo{ClientIP: clientIP, Group: groups}
	if r.URL != nil {
		ri.RawURL = r.URL.RequestURI()
		ri.Path = r.URL.Path
	}
	for i := range ext.RateLimits {
		rule := ext.RateLimits[i]
		if rule.Enabled != nil && !*rule.Enabled {
			continue
		}
		if !advancedRateRuleMatches(rule, r, clientIP, ri) {
			continue
		}
		// 白名单 IP 组
		if len(rule.WhitelistIPGroups) > 0 {
			wl := false
			for _, g := range rule.WhitelistIPGroups {
				if ok, _ := accesslist.Match("group:"+g, ri); ok {
					wl = true
					break
				}
			}
			if wl {
				continue
			}
		}
		session := sessionFromRequest(rule, r, clientIP, wi4(ri.Path))
		key := fmt.Sprintf("ratelimit:adv:%s:%s:%s", siteID, rule.Name, session)
		if rule.OnlyBanURL {
			key += ":" + hash12(ri.Path)
		}
		window := time.Duration(rule.WindowsSec()) * time.Second
		if incr == nil {
			incr = advRateMem.incr
		}
		if cnt := incr(key, window); cnt > int64(rule.Requests) {
			return true, rule.Name
		}
	}
	return false, ""
}

func wi4(s string) string { return s }

func advancedRateRuleMatches(rule wafconf.AdvancedRateRule, r *http.Request, clientIP string, ri accesslist.RequestInfo) bool {
	if len(rule.Paths) > 0 {
		hit := false
		for _, p := range rule.Paths {
			if re, err := regexp.Compile(p); err == nil && re.MatchString(r.URL.Path) {
				hit = true
				break
			}
			if strings.HasPrefix(r.URL.Path, strings.TrimSuffix(p, "*")) && p != "" {
				// 兼容前缀写法（如 /api/）
				if strings.HasSuffix(p, "/") || strings.HasSuffix(p, "*") {
					hit = true
					break
				}
			}
		}
		if !hit {
			return false
		}
	}
	if len(rule.Methods) > 0 {
		hit := false
		for _, m := range rule.Methods {
			if strings.EqualFold(m, r.Method) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	if rule.UAKeyword != "" && !strings.Contains(strings.ToLower(r.UserAgent()), strings.ToLower(rule.UAKeyword)) {
		return false
	}
	if len(rule.IPGroups) > 0 {
		hit := false
		for _, g := range rule.IPGroups {
			if ok, _ := accesslist.Match("group:"+g, ri); ok {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

func sessionFromRequest(rule wafconf.AdvancedRateRule, r *http.Request, clientIP, path string) string {
	switch strings.ToLower(rule.SessionFrom) {
	case "cookie":
		if ck, err := r.Cookie(rule.SessionKey); err == nil && ck.Value != "" {
			return "ck:" + ck.Value
		}
	case "header":
		if v := r.Header.Get(rule.SessionKey); v != "" {
			return "h:" + v
		}
	case "query":
		if v := r.URL.Query().Get(rule.SessionKey); v != "" {
			return "q:" + v
		}
	}
	return "ip:" + clientIP
}

func hash12(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

// ---------- 请求防重放（SL-23） ----------

var replayNonces = struct {
	mu sync.Mutex
	m  map[string]time.Time
}{m: map[string]time.Time{}}

// checkReplayGuard 校验时间戳 + nonce + HMAC 签名；返回空串表示通过，否则为失败原因
func checkReplayGuard(r *http.Request, cfg *wafconf.ReplayConfig, siteID string, now time.Time) string {
	if cfg == nil || !cfg.Enabled || r == nil {
		return ""
	}
	if len(cfg.Paths) > 0 {
		in := false
		for _, p := range cfg.Paths {
			if strings.HasPrefix(r.URL.Path, p) {
				in = true
				break
			}
		}
		if !in {
			return ""
		}
	}
	ts := strings.TrimSpace(r.Header.Get("X-Timestamp"))
	nonce := strings.TrimSpace(r.Header.Get("X-Nonce"))
	sig := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Signature")))
	if ts == "" || nonce == "" || sig == "" {
		return "missing replay protection headers"
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return "invalid timestamp"
	}
	tol := int64(cfg.ToleranceSec)
	if tol <= 0 {
		tol = 300
	}
	diff := now.Unix() - sec
	if diff < 0 {
		diff = -diff
	}
	if diff > tol {
		return "timestamp outside tolerance window"
	}
	mac := hmac.New(sha256.New, []byte(cfg.Secret))
	mac.Write([]byte(ts + "\n" + nonce + "\n" + r.Method + "\n" + r.URL.Path))
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return "invalid signature"
	}
	key := siteID + "|" + nonce
	replayNonces.mu.Lock()
	defer replayNonces.mu.Unlock()
	nowT := now
	for k, exp := range replayNonces.m {
		if nowT.After(exp) {
			delete(replayNonces.m, k)
		}
	}
	if exp, ok := replayNonces.m[key]; ok && nowT.Before(exp) {
		return "nonce already used (replay)"
	}
	replayNonces.m[key] = nowT.Add(time.Duration(tol*2) * time.Second)
	return ""
}

// ---------- 等候室（SL-17） ----------

type waitRoomLimiter struct {
	mu     sync.Mutex
	active int
}

var waitRoomLimiters = struct {
	mu sync.Mutex
	m  map[string]*waitRoomLimiter
}{m: map[string]*waitRoomLimiter{}}

func getWaitRoomLimiter(siteID string) *waitRoomLimiter {
	waitRoomLimiters.mu.Lock()
	defer waitRoomLimiters.mu.Unlock()
	l := waitRoomLimiters.m[siteID]
	if l == nil {
		l = &waitRoomLimiter{}
		waitRoomLimiters.m[siteID] = l
	}
	return l
}

// WaitRoomMiddleware 等候室：并发超过阈值时返回 503 + Retry-After，避免源站被击穿（SL-17）
func WaitRoomMiddleware(site config.SiteConfig, wafRepo interface {
	GetWafConfigBySiteID(siteID string) (*models.WafConfig, error)
}) gin.HandlerFunc {
	return func(c *gin.Context) {
		var wafCfg *models.WafConfig
		if wafRepo != nil {
			// 防止 typed-nil 接口（nil *WafRepository）触发方法调用 panic
			rv := reflect.ValueOf(wafRepo)
			if !(rv.Kind() == reflect.Ptr && rv.IsNil()) {
				wafCfg, _ = wafRepo.GetWafConfigBySiteID(site.ID)
			}
		}
		ext := resolveExtConfig(site, wafCfg)
		if ext == nil || ext.WaitRoom == nil || !ext.WaitRoom.Enabled {
			c.Next()
			return
		}
		wr := ext.WaitRoom
		limiter := getWaitRoomLimiter(site.ID)
		limiter.mu.Lock()
		if limiter.active >= wr.MaxConcurrent {
			limiter.mu.Unlock()
			retry := wr.RetryAfterSec
			if retry <= 0 {
				retry = 3
			}
			c.Header("Retry-After", strconv.Itoa(retry))
			c.Header("Cache-Control", "no-store")
			c.Data(http.StatusServiceUnavailable, "text/html; charset=utf-8", []byte(waitRoomPage(retry)))
			c.Abort()
			return
		}
		limiter.active++
		limiter.mu.Unlock()
		lease := time.Duration(wr.LeaseSec) * time.Second
		if lease <= 0 {
			lease = 30 * time.Second
		}
		released := make(chan struct{})
		go func() {
			select {
			case <-time.After(lease):
				limiter.mu.Lock()
				if limiter.active > 0 {
					limiter.active--
				}
				limiter.mu.Unlock()
			case <-released:
			}
		}()
		defer func() {
			close(released)
		}()
		c.Next()
	}
}

func waitRoomPage(retry int) string {
	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><meta name="robots" content="noindex"><title>Please wait</title>
<meta http-equiv="refresh" content="%d"></head><body style="font-family:system-ui;text-align:center;padding:80px"><h1>Access queue</h1><p>The site is busy. Retrying in %d seconds…</p></body></html>`, retry, retry)
}

// ---------- 高频错误限制（SL-18） ----------

// errorLimitHit 记录一次错误响应并在超阈值时封禁 IP；返回是否触发封禁
func errorLimitHit(req *http.Request, siteID, clientIP string, status int, cfg *wafconf.ErrorRateConfig, redis *extRedis, ps *punish.Service, now time.Time) bool {
	if cfg == nil || !cfg.Enabled || status < 400 {
		return false
	}
	if len(cfg.StatusCodes) > 0 {
		matched := false
		for _, s := range cfg.StatusCodes {
			if s == status {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	window := time.Duration(cfg.WindowSec) * time.Second
	if window <= 0 {
		window = time.Minute
	}
	key := fmt.Sprintf("errorrate:%s:%s", siteID, clientIP)
	cnt := advRateMem.incr(key, window)
	if redis != nil && redis.incr != nil {
		if n, err := redis.incr(key, window); err == nil {
			cnt = n
		}
	}
	if cnt < int64(cfg.Threshold) {
		return false
	}
	if ps != nil {
		ban := cfg.BanSec
		if ban <= 0 {
			ban = 300
		}
		_ = ps.Ban(siteID, clientIP, false, ban, fmt.Sprintf("too many error responses (%d in window)", cnt), now)
		return true
	}
	// 无处罚存储（测试/降级）：内存封禁
	memBans.set(fmt.Sprintf("%s|%s", siteID, clientIP), now.Add(time.Duration(cfg.BanSec)*time.Second))
	return true
}

var memBans = &banTable{m: map[string]time.Time{}}

type banTable struct {
	mu sync.Mutex
	m  map[string]time.Time
}

func (b *banTable) set(key string, until time.Time) {
	b.mu.Lock()
	b.m[key] = until
	b.mu.Unlock()
}

func (b *banTable) active(key string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	until, ok := b.m[key]
	if !ok {
		return false
	}
	if now.After(until) {
		delete(b.m, key)
		return false
	}
	return true
}

// ---------- 自定义拦截页（SL-79） ----------

// renderBlockResponse 输出阻断响应：配置自定义拦截页时渲染 HTML，否则 JSON
func renderBlockResponse(c *gin.Context, ra *resolvedWafAction, reason, requestID string) {
	if strings.TrimSpace(ra.customBlockPage) != "" {
		page := ra.customBlockPage
		page = strings.ReplaceAll(page, "{{reason}}", html.EscapeString(reason))
		page = strings.ReplaceAll(page, "{{request_id}}", html.EscapeString(requestID))
		page = strings.ReplaceAll(page, "{{status}}", "403")
		c.Data(http.StatusForbidden, "text/html; charset=utf-8", []byte(page))
		return
	}
	c.JSON(http.StatusForbidden, gin.H{
		"code":       403,
		"message":    ra.message,
		"reason":     reason,
		"request_id": requestID,
	})
}

// ---------- 小工具 ----------

var _ = net.ParseIP
