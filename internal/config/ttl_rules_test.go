package config

import (
	"testing"
)

func TestEffectiveCacheTTL(t *testing.T) {
	site := &SiteConfig{
		Prerender: PrerenderConfig{
			CacheTTL: 3600,
			TTLRules: []TTLRule{
				{Pattern: "/blog/", TTLSeconds: 86400},
				{Pattern: "*/docs/api/*", TTLSeconds: 300},
				{Pattern: "about", TTLSeconds: 604800},
			},
		},
	}

	cases := []struct {
		url  string
		want int
	}{
		{"http://example.com/blog/post-1", 86400},     // 子串命中规则1
		{"http://example.com/docs/api/v1/users", 300}, // 通配命中规则2
		{"http://example.com/about-us", 604800},       // 子串命中规则3
		{"http://example.com/pricing", 3600},          // 无命中回退站点 TTL
		{"http://example.com/blog/docs/api/x", 86400}, // 首中生效（规则1先于规则2）
	}
	for _, c := range cases {
		if got := site.EffectiveCacheTTL(c.url); got != c.want {
			t.Errorf("EffectiveCacheTTL(%q) = %d, want %d", c.url, got, c.want)
		}
	}
}

func TestEffectiveCacheTTLFallbacks(t *testing.T) {
	// 无规则 → 站点 TTL
	site := &SiteConfig{Prerender: PrerenderConfig{CacheTTL: 7200}}
	if got := site.EffectiveCacheTTL("http://x.com/"); got != 7200 {
		t.Errorf("want 7200, got %d", got)
	}
	// 无规则无 TTL → 0（引擎兜底 24h）
	site2 := &SiteConfig{}
	if got := site2.EffectiveCacheTTL("http://x.com/"); got != 0 {
		t.Errorf("want 0, got %d", got)
	}
	// 非法 pattern 不匹配（fail-safe）
	site3 := &SiteConfig{Prerender: PrerenderConfig{
		CacheTTL: 100,
		TTLRules: []TTLRule{{Pattern: "", TTLSeconds: 999}},
	}}
	if got := site3.EffectiveCacheTTL("http://x.com/"); got != 100 {
		t.Errorf("empty pattern must not match, want 100, got %d", got)
	}
}

func TestValidateTTLRules(t *testing.T) {
	valid := []TTLRule{{Pattern: "/blog/*", TTLSeconds: 3600}}
	if errs := ValidateTTLRules(valid); len(errs) != 0 {
		t.Errorf("valid rules rejected: %v", errs)
	}

	// 超数量
	many := make([]TTLRule, 11)
	for i := range many {
		many[i] = TTLRule{Pattern: "/x/", TTLSeconds: 3600}
	}
	if errs := ValidateTTLRules(many); len(errs) == 0 {
		t.Error("11 rules must be rejected")
	}

	// 非法字符 / TTL 越界
	bad := []TTLRule{
		{Pattern: "/a b", TTLSeconds: 3600},
		{Pattern: "/ok/", TTLSeconds: 10},
		{Pattern: "/ok2/", TTLSeconds: 99999999},
		{Pattern: "", TTLSeconds: 3600},
	}
	errs := ValidateTTLRules(bad)
	if len(errs) != 4 {
		t.Errorf("want 4 errors, got %d: %v", len(errs), errs)
	}
}
