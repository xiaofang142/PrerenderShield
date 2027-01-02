package models

import (
	"time"

	"prerender-shield/internal/wafconf"
)

// WafConfig represents the firewall configuration for a site
type WafConfig struct {
	ID              string `json:"id"`
	SiteID          string `json:"site_id"`
	RateLimitCount  int    `json:"rate_limit_count"`
	RateLimitWindow int    `json:"rate_limit_window"` // in minutes
	CustomBlockPage string `json:"custom_block_page"`
	Enabled         bool   `json:"enabled"`
	// Mode 运行模式：block（默认，阻断）/ observe（观察，仅记录不拦截）
	Mode string `json:"mode,omitempty"`
	// Action 命中动作：block（默认）/ log / challenge / redirect；Mode=observe 时强制为 log
	Action string `json:"action,omitempty"`
	// RedirectURL 动作=redirect 时的跳转目标
	RedirectURL string `json:"redirect_url,omitempty"`
	// IP 处罚策略（WAF-05）：窗口内多次命中自动限时/永久封禁
	PunishEnabled    bool `json:"punish_enabled,omitempty"`
	PunishThreshold  int  `json:"punish_threshold,omitempty"`
	PunishWindowSec  int  `json:"punish_window_sec,omitempty"`
	PunishBanSeconds int  `json:"punish_ban_seconds,omitempty"`
	PunishPermanent  bool `json:"punish_permanent,omitempty"`
	// Ext 站点级扩展防护配置（语义/访问控制/IP 组/JA4/挑战/限频/等候室/错误限制/规则包）
	Ext       *wafconf.ExtConfig `json:"ext,omitempty"`
	CreatedAt time.Time          `json:"created_at"`
	UpdatedAt time.Time          `json:"updated_at"`

	// Relations
	BlockedCountries []BlockedCountry `json:"blocked_countries,omitempty"`
	IPWhitelist      []IPWhitelist    `json:"ip_whitelist,omitempty"`
	IPBlacklist      []IPBlacklist    `json:"ip_blacklist,omitempty"`
}

// BlockedCountry represents a country blocked by WAF
type BlockedCountry struct {
	ID          string `json:"id"`
	WafConfigID string `json:"waf_config_id"`
	CountryCode string `json:"country_code"`
}

// IPWhitelist represents allowed IPs
type IPWhitelist struct {
	ID          string `json:"id"`
	WafConfigID string `json:"waf_config_id"`
	IPAddress   string `json:"ip_address"`
}

// IPBlacklist represents blocked IPs
type IPBlacklist struct {
	ID          string    `json:"id"`
	WafConfigID string    `json:"waf_config_id"`
	IPAddress   string    `json:"ip_address"`
	Reason      string    `json:"reason"`
	CreatedAt   time.Time `json:"created_at"`
}

// AccessLog represents a request log
type AccessLog struct {
	ID          string    `json:"id"`
	SiteID      string    `json:"site_id"`
	RequestID   string    `json:"request_id"`
	IPAddress   string    `json:"ip_address"`
	Country     string    `json:"country"`
	City        string    `json:"city"`
	Method      string    `json:"method"`
	UserAgent   string    `json:"user_agent"`
	RequestPath string    `json:"request_path"`
	StatusCode  int       `json:"status_code"`
	Action      string    `json:"action"` // allow, block, captcha
	RuleID      string    `json:"rule_id"`
	Reason      string    `json:"reason"`
	RiskScore   int       `json:"risk_score,omitempty"`
	JA4         string    `json:"ja4,omitempty"`
	Payload     string    `json:"payload,omitempty"`
	IsCleaned   bool      `json:"is_cleaned"`
	CreatedAt   time.Time `json:"created_at"`
}
