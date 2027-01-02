// Package accesslist 提供多维度访问控制清单匹配与 IP 组管理（SL-42/43/44）。
//
// 条目语法（黑/白名单共用）：
//
//	1.2.3.4            精确 IP
//	10.0.0.0/8         CIDR
//	group:search_bots  引用 IP 组（含内置搜索爬虫组）
//	url:/admin/*       匹配完整 URL 或路径（不含 * 时按子串匹配）
//	ja4:t13d...        JA4 指纹前缀匹配
//	asn:64512          匹配请求的 ASN（来自请求头 X-Client-ASN 或请求上下文）
//	country:CN         匹配 GeoIP 国家代码（由调用方传入）
package accesslist

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/go-redis/redis/v8"
)

// Group IP 组
type Group struct {
	Name      string   `json:"name"`
	Entries   []string `json:"entries"`
	SourceURL string   `json:"source_url,omitempty"` // 订阅地址（定时刷新）
	Builtin   bool     `json:"builtin,omitempty"`
}

// Store IP 组存储
type Store interface {
	List(siteID string) ([]Group, error)
	Save(siteID string, groups []Group) error
}

// MemoryStore 内存实现（测试与单机降级）
type MemoryStore struct {
	mu     sync.RWMutex
	groups map[string][]Group
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{groups: map[string][]Group{}} }

func (m *MemoryStore) List(siteID string) ([]Group, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]Group(nil), m.groups[siteID]...), nil
}

func (m *MemoryStore) Save(siteID string, groups []Group) error {
	m.mu.Lock()
	m.groups[siteID] = append([]Group(nil), groups...)
	m.mu.Unlock()
	return nil
}

// RedisStore 基于 Redis 的实现，key: firewall:ipgroups:<site>
type RedisStore struct{ client *redis.Client }

func NewRedisStore(client *redis.Client) *RedisStore { return &RedisStore{client: client} }

func groupsKey(siteID string) string { return "firewall:ipgroups:" + siteID }

func (r *RedisStore) List(siteID string) ([]Group, error) {
	if r.client == nil {
		return nil, nil
	}
	raw, err := r.client.Get(r.client.Context(), groupsKey(siteID)).Result()
	if err != nil || raw == "" {
		return nil, nil
	}
	var groups []Group
	if err := json.Unmarshal([]byte(raw), &groups); err != nil {
		return nil, nil
	}
	return groups, nil
}

func (r *RedisStore) Save(siteID string, groups []Group) error {
	if r.client == nil {
		return nil
	}
	b, err := json.Marshal(groups)
	if err != nil {
		return err
	}
	return r.client.Set(r.client.Context(), groupsKey(siteID), string(b), 0).Err()
}

// BuiltinGroups 内置 IP 组：搜索爬虫常用声明网段（Googlebot/Bingbot/Baiduspider 部分官方段）。
// 生产环境应通过订阅清单或 BotVerify 的官方 IP 段文件更新完整列表。
func BuiltinGroups() []Group {
	return []Group{{
		Name:    "search_engines",
		Builtin: true,
		Entries: []string{
			"66.249.64.0/19",  // Googlebot
			"66.249.66.0/23",  // Googlebot
			"157.55.39.0/24",  // Bingbot
			"40.77.167.0/24",  // Bingbot
			"207.46.13.0/24",  // Bingbot
			"220.181.38.0/24", // Baiduspider
			"123.125.71.0/25", // Baiduspider
			"180.76.15.0/24",  // Baiduspider
		},
	}}
}

// RequestInfo 用于匹配的请求信息快照
type RequestInfo struct {
	ClientIP string
	RawURL   string
	Path     string
	JA4      string
	ASN      string
	Country  string
	Group    map[string]Group // 已解析的组（按名称）
}

// InfoFromRequest 从请求提取匹配所需信息。
// JA4 来源：X-JA4 头；ASN 来源：X-Client-ASN 头；Country 来源：X-Country 头（由上游/中间件注入）。
func InfoFromRequest(r *http.Request, clientIP, ja4, country string) RequestInfo {
	ri := RequestInfo{ClientIP: clientIP, JA4: ja4, Country: country}
	if r != nil {
		if r.URL != nil {
			ri.RawURL = r.URL.RequestURI()
			ri.Path = r.URL.Path
		}
		ri.ASN = strings.TrimSpace(r.Header.Get("X-Client-ASN"))
		if c := strings.TrimSpace(r.Header.Get("X-Country")); c != "" && ri.Country == "" {
			ri.Country = c
		}
	}
	return ri
}

// IndexGroups 将组列表转为 name → Group 索引（内置组始终可用）
func IndexGroups(groups []Group) map[string]Group {
	idx := map[string]Group{}
	for _, g := range BuiltinGroups() {
		idx[g.Name] = g
	}
	for _, g := range groups {
		idx[g.Name] = g
	}
	return idx
}

// Match 判断单个条目是否命中
func Match(entry string, ri RequestInfo) (bool, string) {
	e := strings.TrimSpace(entry)
	if e == "" {
		return false, ""
	}
	lower := strings.ToLower(e)
	switch {
	case strings.HasPrefix(lower, "group:"):
		name := strings.TrimSpace(e[len("group:"):])
		g, ok := ri.Group[name]
		if !ok {
			return false, ""
		}
		for _, sub := range g.Entries {
			if ok, hit := Match(sub, ri); ok {
				return true, "group:" + name + " -> " + hit
			}
		}
		return false, ""
	case strings.HasPrefix(lower, "url:"):
		pattern := e[len("url:"):]
		if matchURL(pattern, ri) {
			return true, e
		}
		return false, ""
	case strings.HasPrefix(lower, "ja4:"):
		prefix := strings.ToLower(e[4:])
		if ri.JA4 != "" && strings.HasPrefix(strings.ToLower(ri.JA4), prefix) {
			return true, e
		}
		return false, ""
	case strings.HasPrefix(lower, "asn:"):
		want := strings.TrimSpace(e[4:])
		return want != "" && want == strings.TrimSpace(ri.ASN), e
	case strings.HasPrefix(lower, "country:"):
		return strings.EqualFold(strings.TrimSpace(e[8:]), strings.TrimSpace(ri.Country)), e
	}

	// IP / CIDR
	if strings.Contains(e, "/") {
		if _, ipnet, err := net.ParseCIDR(e); err == nil {
			if ip := net.ParseIP(ri.ClientIP); ip != nil && ipnet.Contains(ip) {
				return true, e
			}
		}
		return false, ""
	}
	if ip := net.ParseIP(e); ip != nil {
		if cip := net.ParseIP(ri.ClientIP); cip != nil && ip.Equal(cip) {
			return true, e
		}
	}
	return false, ""
}

func matchURL(pattern string, ri RequestInfo) bool {
	if pattern == "" {
		return false
	}
	targets := []string{ri.RawURL, ri.Path}
	if strings.Contains(pattern, "*") {
		// 简单通配：按 * 分段做前缀/包含匹配（"*" 表示任意）
		parts := strings.Split(pattern, "*")
		for _, t := range targets {
			if t == "" {
				continue
			}
			pos := 0
			ok := true
			for i, p := range parts {
				if p == "" {
					continue
				}
				idx := strings.Index(t[pos:], p)
				if idx < 0 {
					ok = false
					break
				}
				if i == 0 && !strings.HasPrefix(pattern, "*") && idx != 0 {
					ok = false
					break
				}
				pos += idx + len(p)
			}
			if ok {
				return true
			}
		}
		return false
	}
	for _, t := range targets {
		if t != "" && strings.Contains(t, pattern) {
			return true
		}
	}
	return false
}

// MatchList 判断条目列表是否命中，返回命中的原始条目
func MatchList(entries []string, ri RequestInfo) (bool, string) {
	for _, e := range entries {
		if ok, hit := Match(e, ri); ok {
			return true, hit
		}
	}
	return false, ""
}
