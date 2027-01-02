// Package siteauth 实现站点级访问认证：Basic/表单登录、OIDC/GitHub、LDAP、访客管理与审批、
// 条件路径、强制 TOTP 与基于共享 Cookie 的轻量 SSO（SL-30/31/33/36/38/39/40/41）。
package siteauth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-redis/redis/v8"
	"golang.org/x/crypto/bcrypt"
)

const configKeyPrefix = "siteauth:config:"

// Mode 认证方式
const (
	ModeBasic = "basic"
	ModeForm  = "form"
	ModeOIDC  = "oidc"
	ModeLDAP  = "ldap"
)

// Visitor 站点访客账号（SL-39/41）
type Visitor struct {
	Username    string    `json:"username"`
	Password    string    `json:"password,omitempty"` // bcrypt 哈希，API 返回时清空
	Email       string    `json:"email,omitempty"`
	Status      string    `json:"status"` // pending / approved / rejected
	TOTPSecret  string    `json:"totp_secret,omitempty"`
	TOTPEnabled bool      `json:"totp_enabled,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// OIDCConfig OpenID Connect / GitHub 配置
type OIDCConfig struct {
	Provider       string   `json:"provider,omitempty"` // oidc（默认）| github
	Issuer         string   `json:"issuer,omitempty"`
	ClientID       string   `json:"client_id,omitempty"`
	ClientSecret   string   `json:"client_secret,omitempty"`
	RedirectURL    string   `json:"redirect_url,omitempty"`
	Scopes         []string `json:"scopes,omitempty"`
	AllowedEmails  []string `json:"allowed_emails,omitempty"`
	AllowedDomains []string `json:"allowed_domains,omitempty"`
	GitHubOrgs     []string `json:"github_orgs,omitempty"`
}

// LDAPConfig LDAP 配置（简单绑定）
type LDAPConfig struct {
	Host       string `json:"host,omitempty"`
	Port       int    `json:"port,omitempty"`
	UseTLS     bool   `json:"use_tls,omitempty"`
	UserDN     string `json:"user_dn,omitempty"` // 如 uid={username},ou=people,dc=example,dc=com
	BaseDN     string `json:"base_dn,omitempty"`
	BindDN     string `json:"bind_dn,omitempty"`
	BindPass   string `json:"bind_pass,omitempty"`
	TimeoutSec int    `json:"timeout_sec,omitempty"`
}

// Config 站点认证配置
type Config struct {
	Enabled       bool        `json:"enabled"`
	Mode          string      `json:"mode"`                    // basic / form / oidc / ldap
	Paths         []string    `json:"paths,omitempty"`         // 为空=全站；前缀或正则（^ 开头按正则）
	WhitelistIPs  []string    `json:"whitelist_ips,omitempty"` // 条件加白（CIDR/IP）
	CookieDomain  string      `json:"cookie_domain,omitempty"` // 共享父域实现轻量 SSO
	SessionSecret string      `json:"session_secret,omitempty"`
	SessionTTLSec int         `json:"session_ttl_sec,omitempty"`
	TOTPRequired  bool        `json:"totp_required,omitempty"`
	Visitors      []Visitor   `json:"visitors,omitempty"`
	OIDC          *OIDCConfig `json:"oidc,omitempty"`
	LDAP          *LDAPConfig `json:"ldap,omitempty"`
	LoginTitle    string      `json:"login_title,omitempty"`
	UpdatedAt     time.Time   `json:"updated_at,omitempty"`
}

// Validate 校验配置
func (c *Config) Validate() error {
	switch strings.ToLower(c.Mode) {
	case ModeBasic, ModeForm, ModeOIDC, ModeLDAP:
	default:
		return errors.New("mode must be basic, form, oidc or ldap")
	}
	for _, p := range c.Paths {
		if strings.HasPrefix(p, "^") {
			if _, err := regexp.Compile(p); err != nil {
				return fmt.Errorf("invalid path regex %q: %v", p, err)
			}
		}
	}
	for _, ip := range c.WhitelistIPs {
		if net.ParseIP(ip) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(ip); err != nil {
			return fmt.Errorf("invalid whitelist ip/cidr %q", ip)
		}
	}
	if strings.EqualFold(c.Mode, ModeOIDC) && c.OIDC != nil && c.OIDC.Provider != "github" {
		if c.OIDC.Issuer == "" || c.OIDC.ClientID == "" || c.OIDC.RedirectURL == "" {
			return errors.New("oidc requires issuer, client_id and redirect_url")
		}
		if _, err := url.Parse(c.OIDC.Issuer); err != nil {
			return fmt.Errorf("invalid oidc issuer: %v", err)
		}
	}
	if strings.EqualFold(c.Mode, ModeLDAP) {
		if c.LDAP == nil || c.LDAP.Host == "" || c.LDAP.UserDN == "" {
			return errors.New("ldap requires host and user_dn")
		}
	}
	if c.TOTPRequired && !strings.EqualFold(c.Mode, ModeForm) && !strings.EqualFold(c.Mode, ModeBasic) {
		return errors.New("totp_required only supported for form/basic mode")
	}
	if c.SessionTTLSec <= 0 {
		c.SessionTTLSec = 86400
	}
	return nil
}

// Store 配置存储接口
type Store interface {
	Get(siteID string) (*Config, error)
	Save(siteID string, cfg *Config) error
}

// RedisStore Redis 配置存储（带 2 秒内存缓存，减少每请求 RTT）
type RedisStore struct {
	client *redis.Client
	mu     map[string]*cacheItem
}

type cacheItem struct {
	cfg *Config
	exp time.Time
}

// NewRedisStore 创建 Redis 存储
func NewRedisStore(client *redis.Client) *RedisStore {
	return &RedisStore{client: client, mu: map[string]*cacheItem{}}
}

// Get 读取站点认证配置（缓存 2s）
func (s *RedisStore) Get(siteID string) (*Config, error) {
	if s == nil || s.client == nil {
		return nil, nil
	}
	if it, ok := s.mu[siteID]; ok && time.Now().Before(it.exp) {
		return it.cfg, nil
	}
	raw, err := s.client.Get(context.Background(), configKeyPrefix+siteID).Result()
	if err == redis.Nil {
		s.mu[siteID] = &cacheItem{cfg: nil, exp: time.Now().Add(2 * time.Second)}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return nil, err
	}
	s.mu[siteID] = &cacheItem{cfg: &cfg, exp: time.Now().Add(2 * time.Second)}
	return &cfg, nil
}

// Save 保存站点认证配置
func (s *RedisStore) Save(siteID string, cfg *Config) error {
	if s == nil || s.client == nil {
		return errors.New("siteauth store unavailable")
	}
	cfg.UpdatedAt = time.Now()
	if cfg.SessionSecret == "" {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err == nil {
			cfg.SessionSecret = hex.EncodeToString(buf)
		}
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := s.client.Set(context.Background(), configKeyPrefix+siteID, data, 0).Err(); err != nil {
		return err
	}
	s.mu[siteID] = &cacheItem{cfg: cfg, exp: time.Now().Add(2 * time.Second)}
	return nil
}

// MemoryStore 内存实现（测试用）
type MemoryStore struct{ data map[string]*Config }

func NewMemoryStore() *MemoryStore { return &MemoryStore{data: map[string]*Config{}} }

func (m *MemoryStore) Get(siteID string) (*Config, error) { return m.data[siteID], nil }
func (m *MemoryStore) Save(siteID string, cfg *Config) error {
	cfg.UpdatedAt = time.Now()
	m.data[siteID] = cfg
	return nil
}

// HashPassword 生成 bcrypt 哈希
func HashPassword(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(h), err
}

// VerifyPassword 校验密码
func VerifyPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// CookieName 站点认证 Cookie 名（固定名 + 父域可实现多站点 SSO）
func CookieName() string { return "__ps_siteauth" }

// SignSession 生成 HMAC 会话令牌
func SignSession(secret, username string, exp int64) string {
	payload := fmt.Sprintf("%s|%d", username, exp)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	sig := hex.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
}

// VerifySession 校验会话令牌，返回用户名
func VerifySession(secret, token string, now time.Time) (string, bool) {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	payload := string(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(raw)
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(parts[1])) {
		return "", false
	}
	kv := strings.SplitN(payload, "|", 2)
	if len(kv) != 2 {
		return "", false
	}
	var exp int64
	if _, err := fmt.Sscanf(kv[1], "%d", &exp); err != nil {
		return "", false
	}
	if exp < now.Unix() {
		return "", false
	}
	return kv[0], true
}

// PathProtected 判断路径是否受保护
func (c *Config) PathProtected(path string) bool {
	if len(c.Paths) == 0 {
		return true
	}
	for _, p := range c.Paths {
		if strings.HasPrefix(p, "^") {
			if re, err := regexp.Compile(p); err == nil && re.MatchString(path) {
				return true
			}
			continue
		}
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// IPWhitelisted 判断 IP 是否在条件加白列表
func (c *Config) IPWhitelisted(ip string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, item := range c.WhitelistIPs {
		if net.ParseIP(item).Equal(parsed) {
			return true
		}
		if _, nw, err := net.ParseCIDR(item); err == nil && nw.Contains(parsed) {
			return true
		}
	}
	return false
}

// FindVisitor 按用户名查找访客
func (c *Config) FindVisitor(username string) *Visitor {
	for i := range c.Visitors {
		if c.Visitors[i].Username == username {
			return &c.Visitors[i]
		}
	}
	return nil
}

// Sanitized 返回移除密码哈希的副本（API 输出用）
func (c *Config) Sanitized() *Config {
	cp := *c
	cp.Visitors = make([]Visitor, len(c.Visitors))
	for i, v := range c.Visitors {
		v.Password = ""
		if v.TOTPSecret != "" {
			v.TOTPSecret = ""
		}
		cp.Visitors[i] = v
	}
	if cp.OIDC != nil {
		o := *cp.OIDC
		o.ClientSecret = ""
		cp.OIDC = &o
	}
	if cp.LDAP != nil {
		l := *cp.LDAP
		l.BindPass = ""
		cp.LDAP = &l
	}
	cp.SessionSecret = ""
	return &cp
}

// setCookie 写会话 Cookie
func setCookie(w http.ResponseWriter, cfg *Config, username string) {
	exp := time.Now().Add(time.Duration(cfg.SessionTTLSec) * time.Second)
	tok := SignSession(cfg.SessionSecret, username, exp.Unix())
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName(),
		Value:    tok,
		Path:     "/",
		Domain:   cfg.CookieDomain,
		Expires:  exp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   false,
	})
	_ = exp
}

// currentUser 从 Cookie 解析已认证用户
func currentUser(r *http.Request, cfg *Config) string {
	c, err := r.Cookie(CookieName())
	if err != nil {
		return ""
	}
	u, ok := VerifySession(cfg.SessionSecret, c.Value, time.Now())
	if !ok {
		return ""
	}
	return u
}
