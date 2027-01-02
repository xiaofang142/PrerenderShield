// Package wafconf 定义 WAF 扩展能力的站点级配置模型（持久化于 WafConfig.Ext）。
package wafconf

import (
	"errors"
	"fmt"
	"net"
	"strings"
)

// ExtConfig 站点 WAF 扩展配置。
type ExtConfig struct {
	Semantic              *SemanticConfig     `json:"semantic,omitempty"`
	Performance           *PerformanceConfig  `json:"performance,omitempty"`
	Access                *AccessConfig       `json:"access,omitempty"`
	IPGroups              map[string][]string `json:"ip_groups,omitempty"`
	ASNPrefixes           []ASNPrefix         `json:"asn_prefixes,omitempty"`
	JA4                   *JA4Config          `json:"ja4,omitempty"`
	Challenge             *ChallengeConfig    `json:"challenge,omitempty"`
	ConditionalChallenges []ConditionalRule   `json:"conditional_challenges,omitempty"`
	Replay                *ReplayConfig       `json:"replay,omitempty"`
	RateLimits            []AdvancedRateRule  `json:"rate_limits,omitempty"`
	WaitRoom              *WaitRoomConfig     `json:"wait_room,omitempty"`
	ErrorRate             *ErrorRateConfig    `json:"error_rate,omitempty"`
	RulePacks             []RulePackRef       `json:"rule_packs,omitempty"`
	PayloadLogging        bool                `json:"payload_logging,omitempty"`
}

type SemanticConfig struct {
	Enabled  *bool  `json:"enabled,omitempty"`
	Strength string `json:"strength,omitempty"` // low=仅观察 / medium / high
}

type PerformanceConfig struct {
	Strength       string `json:"strength,omitempty"` // low=仅 critical / medium / high
	MatchTimeoutMs int    `json:"match_timeout_ms,omitempty"`
	MaxBodyBytes   int    `json:"max_body_bytes,omitempty"`
}

type AccessEntry struct {
	Dimension string `json:"dimension"` // ip / cidr / url / ip_group / ja4 / country / asn
	Value     string `json:"value"`
	Reason    string `json:"reason,omitempty"`
}

type AccessConfig struct {
	Blacklist []AccessEntry `json:"blacklist,omitempty"`
	Whitelist []AccessEntry `json:"whitelist,omitempty"`
}

type ASNPrefix struct {
	CIDR string `json:"cidr"`
	ASN  string `json:"asn"`
}

type JA4Config struct {
	Enabled   *bool    `json:"enabled,omitempty"`
	Blacklist []string `json:"blacklist,omitempty"`
	LogHeader bool     `json:"log_header,omitempty"`
}

type ChallengeConfig struct {
	Mode       string `json:"mode,omitempty"` // js / cookie / math
	Title      string `json:"title,omitempty"`
	Message    string `json:"message,omitempty"`
	ThemeColor string `json:"theme_color,omitempty"`
}

type ConditionalRule struct {
	Name      string   `json:"name"`
	Paths     []string `json:"paths,omitempty"`
	Methods   []string `json:"methods,omitempty"`
	UAKeyword string   `json:"ua_keyword,omitempty"`
	CIDRs     []string `json:"cidrs,omitempty"`
	Countries []string `json:"countries,omitempty"`
	Exclude   bool     `json:"exclude,omitempty"`
	Enabled   *bool    `json:"enabled,omitempty"`
	Mode      string   `json:"mode,omitempty"`
}

type ReplayConfig struct {
	Enabled      bool     `json:"enabled"`
	Secret       string   `json:"secret"`
	ToleranceSec int      `json:"tolerance_sec,omitempty"`
	Paths        []string `json:"paths,omitempty"`
}

type AdvancedRateRule struct {
	Name              string   `json:"name"`
	Paths             []string `json:"paths,omitempty"`
	Methods           []string `json:"methods,omitempty"`
	UAKeyword         string   `json:"ua_keyword,omitempty"`
	IPGroups          []string `json:"ip_groups,omitempty"`
	SessionFrom       string   `json:"session_from,omitempty"` // cookie / header / query
	SessionKey        string   `json:"session_key,omitempty"`
	Requests          int      `json:"requests"`
	WindowSec         int      `json:"window_sec"`
	OnlyBanURL        bool     `json:"only_ban_url,omitempty"`
	WhitelistIPGroups []string `json:"whitelist_ip_groups,omitempty"`
	Enabled           *bool    `json:"enabled,omitempty"`
}

func (r AdvancedRateRule) WindowsSec() int {
	if r.WindowSec <= 0 {
		return 60
	}
	return r.WindowSec
}

type WaitRoomConfig struct {
	Enabled       bool `json:"enabled"`
	MaxConcurrent int  `json:"max_concurrent"`
	LeaseSec      int  `json:"lease_sec"`
	RetryAfterSec int  `json:"retry_after_sec"`
}

type ErrorRateConfig struct {
	Enabled     bool  `json:"enabled"`
	StatusCodes []int `json:"status_codes"`
	Threshold   int   `json:"threshold"`
	WindowSec   int   `json:"window_sec"`
	BanSec      int   `json:"ban_sec"`
}

type RulePackRef struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// ---------- 帮助函数 ----------

func BoolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func NormalizeASN(s string) string {
	s = strings.TrimSpace(strings.ToUpper(s))
	s = strings.TrimPrefix(s, "AS")
	return s
}

func MatchCIDROrIP(ip string, list []string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			if _, network, err := net.ParseCIDR(item); err == nil && network.Contains(parsed) {
				return true
			}
			continue
		}
		if p := net.ParseIP(item); p != nil && p.Equal(parsed) {
			return true
		}
	}
	return false
}

// Validate 校验扩展配置合法性
func (c *ExtConfig) Validate() error {
	if c == nil {
		return nil
	}
	if c.Semantic != nil {
		if err := validLevel(c.Semantic.Strength, "semantic.strength"); err != nil {
			return err
		}
	}
	if c.Performance != nil {
		if err := validLevel(c.Performance.Strength, "performance.strength"); err != nil {
			return err
		}
	}
	if c.Access != nil {
		for _, e := range append(append([]AccessEntry{}, c.Access.Blacklist...), c.Access.Whitelist...) {
			if strings.TrimSpace(e.Value) == "" {
				return errors.New("access entry value is required")
			}
			switch strings.ToLower(strings.TrimSpace(e.Dimension)) {
			case "ip", "cidr", "url", "ip_group", "ja4", "country", "asn":
			default:
				return fmt.Errorf("unsupported access dimension %q", e.Dimension)
			}
		}
	}
	if c.Challenge != nil {
		switch strings.ToLower(c.Challenge.Mode) {
		case "", "js", "cookie", "math":
		default:
			return errors.New("challenge.mode must be js, cookie or math")
		}
	}
	for i := range c.ConditionalChallenges {
		if strings.TrimSpace(c.ConditionalChallenges[i].Name) == "" {
			return fmt.Errorf("conditional_challenges[%d].name is required", i)
		}
	}
	if r := c.Replay; r != nil && r.Enabled {
		if strings.TrimSpace(r.Secret) == "" {
			return errors.New("replay.secret is required when replay enabled")
		}
		if r.ToleranceSec < 0 || r.ToleranceSec > 3600 {
			return errors.New("replay.tolerance_sec must be between 0 and 3600")
		}
	}
	for i := range c.RateLimits {
		r := c.RateLimits[i]
		if strings.TrimSpace(r.Name) == "" {
			return fmt.Errorf("rate_limits[%d].name is required", i)
		}
		if r.Requests <= 0 || r.WindowSec <= 0 || r.WindowSec > 1800 {
			return fmt.Errorf("rate_limits[%d]: requests>0 and 0<window_sec<=1800 required", i)
		}
	}
	if w := c.WaitRoom; w != nil && w.Enabled && w.MaxConcurrent <= 0 {
		return errors.New("wait_room.max_concurrent must be > 0")
	}
	if e := c.ErrorRate; e != nil && e.Enabled {
		if e.Threshold <= 0 || e.WindowSec <= 0 {
			return errors.New("error_rate.threshold and window_sec must be > 0")
		}
	}
	return nil
}

func validLevel(s, field string) error {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "low", "medium", "high":
		return nil
	default:
		return fmt.Errorf("%s must be low, medium or high", field)
	}
}
