// Package rulepack 实现可版本化的 WAF 规则包与在线/离线更新（SL-04 / SL-05 / SL-09）。
//
// 设计：
//   - 规则包是一组正则规则（基础级别 base / 加强级别 strict），带版本号与可选 HMAC 签名；
//   - 持久化在 Redis：firewall:rulepack:<siteID>，检测器 5s 热读，修改无需重启；
//   - 在线更新：GET 远端 URL 的 JSON，校验 HMAC-SHA256（header X-Rulepack-Signature，或 pack.Signature），
//     失败时不覆盖现有规则包（保留上一版）。
package rulepack

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"prerender-shield/internal/firewall/types"
)

// Rule 单条规则
type Rule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Pattern     string `json:"pattern"`
	Severity    string `json:"severity"` // high | critical | medium | low
	Description string `json:"description,omitempty"`
}

// Pack 规则包
type Pack struct {
	Name      string    `json:"name"`
	Version   string    `json:"version"`
	Level     string    `json:"level"` // base | strict
	UpdatedAt time.Time `json:"updated_at"`
	Rules     []Rule    `json:"rules"`
	Signature string    `json:"signature,omitempty"` // HMAC-SHA256(secret, 规范化内容)
}

// BuiltinStrict 内置加强规则包（默认不启用，可在 WAF 设置中开启或通过导入/订阅覆盖）
func BuiltinStrict() Pack {
	return Pack{
		Name:      "builtin-strict",
		Version:   "2027.01.1",
		Level:     "strict",
		UpdatedAt: time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC),
		Rules: []Rule{
			{ID: "rp-001", Name: "Log4Shell JNDI", Pattern: `\$\{jndi:(ldap|rmi|dns|iiop|http|https)://`, Severity: "critical"},
			{ID: "rp-002", Name: "Spring4Shell class.module", Pattern: `class\.module\.classLoader`, Severity: "critical"},
			{ID: "rp-003", Name: "Struts OGNL", Pattern: `%\{\(#_memberAccess`, Severity: "critical"},
			{ID: "rp-004", Name: "JNDI lookup", Pattern: `\$\{jndi:`, Severity: "high"},
			{ID: "rp-005", Name: "Shellshock", Pattern: `\(\)\s*\{\s*:\s*;\s*\}\s*;\s*`, Severity: "critical"},
			{ID: "rp-006", Name: "WebShell eval", Pattern: `(eval|assert)\s*\(\s*\$_(POST|GET|REQUEST|COOKIE)`, Severity: "high"},
			{ID: "rp-007", Name: "PHP callback webshell", Pattern: `(base64_decode|str_rot13|gzinflate)\s*\(\s*\$_(POST|GET|REQUEST)`, Severity: "high"},
			{ID: "rp-008", Name: "CRLF header injection", Pattern: `(\r\n|\n)\s*(Set-Cookie|Location|Content-Length)\s*:`, Severity: "high"},
			{ID: "rp-009", Name: "NoSQL operator injection", Pattern: `\$(ne|gt|lt|gte|lte|regex|where)\s*:`, Severity: "medium"},
			{ID: "rp-010", Name: "Git config exposure", Pattern: `/\.git/(config|HEAD|index)`, Severity: "high"},
			{ID: "rp-011", Name: "Env file probe", Pattern: `(^|/)(\.env|\.aws/credentials|id_rsa)(\?|$)`, Severity: "high"},
			{ID: "rp-012", Name: "Kubernetes API abuse", Pattern: `/api/v1/namespaces/.*/secrets`, Severity: "high"},
			{ID: "rp-013", Name: "GraphQL introspection probe", Pattern: `__schema\s*\{`, Severity: "medium"},
			{ID: "rp-014", Name: "SSTI template injection", Pattern: `(\{\{.*(__class__|config|self)\..*\}\}|<%=.*Runtime.*%>)`, Severity: "high"},
			{ID: "rp-015", Name: "LDAP injection", Pattern: `(\*\)\(\w+=|\)\(|=\*\))`, Severity: "medium"},
		},
	}
}

// ValidLevel 校验规则包级别
func ValidLevel(level string) bool {
	return level == "" || level == "base" || level == "strict"
}

// Normalize 校验并补默认值
func (p *Pack) Normalize() error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		p.Name = "custom"
	}
	if p.Version == "" {
		p.Version = "1.0.0"
	}
	if p.Level == "" {
		p.Level = "base"
	}
	if !ValidLevel(p.Level) {
		return fmt.Errorf("invalid rulepack level %q (base|strict)", p.Level)
	}
	seen := map[string]bool{}
	for i := range p.Rules {
		r := &p.Rules[i]
		r.ID = strings.TrimSpace(r.ID)
		if r.ID == "" {
			return fmt.Errorf("rule #%d missing id", i)
		}
		if seen[r.ID] {
			return fmt.Errorf("duplicate rule id %q", r.ID)
		}
		seen[r.ID] = true
		if r.Name == "" {
			r.Name = r.ID
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return fmt.Errorf("rule %s invalid regex: %w", r.ID, err)
		}
		switch r.Severity {
		case "high", "critical", "medium", "low":
		case "":
			r.Severity = "high"
		default:
			return fmt.Errorf("rule %s invalid severity %q", r.ID, r.Severity)
		}
	}
	p.UpdatedAt = time.Now().UTC()
	return nil
}

// Sign 计算规则包签名（对 Name|Version|Level|UpdatedAt|rules 的稳定 JSON 做 HMAC-SHA256）
func (p *Pack) Sign(secret string) string {
	if secret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(p.canonical()))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature 校验签名（secret 为空时跳过签名校验）
func (p *Pack) VerifySignature(secret string) bool {
	if secret == "" {
		return true
	}
	if p.Signature == "" {
		return false
	}
	want := p.Sign(secret)
	return hmac.Equal([]byte(strings.ToLower(p.Signature)), []byte(want))
}

func (p *Pack) canonical() string {
	rules, _ := json.Marshal(p.Rules)
	return fmt.Sprintf("%s|%s|%s|%s|%s", p.Name, p.Version, p.Level, p.UpdatedAt.UTC().Format(time.RFC3339), rules)
}

// RedisClient 最小 Redis 接口
type RedisClient interface {
	Get(key string) (string, error)
	Set(key, value string, ttl time.Duration) error
}

// Store 规则包存储（Redis 或内存）
type Store interface {
	Load(siteID string) (*Pack, error)
	Save(siteID string, p *Pack) error
}

// MemoryStore 内存存储（测试）
type MemoryStore struct {
	mu    sync.RWMutex
	packs map[string]*Pack
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{packs: map[string]*Pack{}} }

func (m *MemoryStore) Load(siteID string) (*Pack, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p := m.packs[siteID]
	if p == nil {
		return nil, nil
	}
	cp := *p
	cp.Rules = append([]Rule(nil), p.Rules...)
	return &cp, nil
}

func (m *MemoryStore) Save(siteID string, p *Pack) error {
	m.mu.Lock()
	cp := *p
	cp.Rules = append([]Rule(nil), p.Rules...)
	m.packs[siteID] = &cp
	m.mu.Unlock()
	return nil
}

// RedisStore Redis 存储
type RedisStore struct{ client RedisClient }

func NewRedisStore(client RedisClient) *RedisStore { return &RedisStore{client: client} }

func packKey(siteID string) string { return "firewall:rulepack:" + siteID }

func (r *RedisStore) Load(siteID string) (*Pack, error) {
	if r.client == nil {
		return nil, nil
	}
	raw, err := r.client.Get(packKey(siteID))
	if err != nil || raw == "" {
		return nil, nil
	}
	var p Pack
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, nil
	}
	return &p, nil
}

func (r *RedisStore) Save(siteID string, p *Pack) error {
	if r.client == nil {
		return errors.New("rulepack store unavailable")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return r.client.Set(packKey(siteID), string(b), 0)
}

// FetchFromURL 从远端拉取规则包（HTTP 客户端可注入，用于测试/出站代理）
func FetchFromURL(client *http.Client, url, secret string) (*Pack, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("rulepack fetch status %d", resp.StatusCode)
	}
	limit := http.MaxBytesReader(nil, resp.Body, 1<<20)
	var p Pack
	if err := json.NewDecoder(limit).Decode(&p); err != nil {
		return nil, err
	}
	if secret != "" {
		if sig := strings.TrimSpace(resp.Header.Get("X-Rulepack-Signature")); sig != "" {
			p.Signature = sig
		}
		if !p.VerifySignature(secret) {
			return nil, errors.New("rulepack signature verification failed")
		}
	}
	if err := p.Normalize(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Detector 规则包检测器（CoreDetector）：5s 缓存热读站点规则包
type Detector struct {
	siteID   string
	store    Store
	mu       sync.RWMutex
	pack     *Pack
	compiled []*regexp.Regexp
	lastLoad time.Time
	now      func() time.Time
}

const cacheTTL = 5 * time.Second

func NewDetector(siteID string, store Store) *Detector {
	return &Detector{siteID: siteID, store: store, now: time.Now}
}

func (d *Detector) Name() string { return "rulepack" }

func (d *Detector) load() {
	d.mu.RLock()
	fresh := d.pack != nil && d.now().Sub(d.lastLoad) < cacheTTL
	d.mu.RUnlock()
	if fresh || d.store == nil {
		return
	}
	p, err := d.store.Load(d.siteID)
	if err != nil || p == nil {
		return
	}
	compiled := make([]*regexp.Regexp, len(p.Rules))
	for i, r := range p.Rules {
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			compiled[i] = nil
			continue
		}
		compiled[i] = re
	}
	d.mu.Lock()
	d.pack = p
	d.compiled = compiled
	d.lastLoad = d.now()
	d.mu.Unlock()
}

// SetPack 直接热更新（测试/本地管理）
func (d *Detector) SetPack(p *Pack) {
	compiled := make([]*regexp.Regexp, len(p.Rules))
	for i, r := range p.Rules {
		compiled[i], _ = regexp.Compile(r.Pattern)
	}
	d.mu.Lock()
	d.pack = p
	d.compiled = compiled
	d.lastLoad = d.now()
	d.mu.Unlock()
}

// Detect 扫描请求行、查询串、头与表单值
func (d *Detector) Detect(req *http.Request) ([]types.Threat, error) {
	if req == nil {
		return nil, nil
	}
	d.load()
	d.mu.RLock()
	pack := d.pack
	compiled := d.compiled
	d.mu.RUnlock()
	if pack == nil || len(pack.Rules) == 0 {
		return nil, nil
	}

	var targets []string
	if req.URL != nil {
		targets = append(targets, req.URL.RequestURI(), req.URL.Path)
		if req.URL.RawQuery != "" {
			targets = append(targets, req.URL.RawQuery)
		}
	}
	targets = append(targets, req.UserAgent())
	for name, vals := range req.Header {
		targets = append(targets, name+": "+strings.Join(vals, ","))
	}
	for name, vals := range req.Form {
		targets = append(targets, name+"="+strings.Join(vals, "&"))
	}

	var threats []types.Threat
	for i, r := range pack.Rules {
		re := compiled[i]
		if re == nil {
			continue
		}
		for _, t := range targets {
			if re.MatchString(t) {
				threats = append(threats, types.Threat{
					Type:     "rulepack",
					SubType:  pack.Level,
					Severity: r.Severity,
					Message:  fmt.Sprintf("rulepack %s/%s: %s", pack.Name, pack.Version, r.Name),
					RuleID:   r.ID,
					RuleName: r.Name,
					SourceIP: req.RemoteAddr,
					Details:  map[string]interface{}{"pack": pack.Name, "version": pack.Version},
				})
				break
			}
		}
	}
	return threats, nil
}
