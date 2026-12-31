package config

import (
	"fmt"
	"regexp"
	"strings"
)

// EffectiveCacheTTL 按缓存 TTL 分级规则计算 URL 的有效业务 TTL（秒）。
// 优先级：TTLRules 首中 > Prerender.CacheTTL > 引擎默认（返回 0 由引擎兜底 24h）。
// 匹配语义（对齐 prerender.io custom cache expiration）：
//   - pattern 含 * 时译为正则（其余字符按字面量）；
//   - 无 * 时为子串包含匹配；
//   - 匹配对象为完整 URL（含 scheme/host/path/query）。
func (s *SiteConfig) EffectiveCacheTTL(rawURL string) int {
	for _, rule := range s.Prerender.TTLRules {
		if ttlRuleMatch(rule.Pattern, rawURL) {
			return rule.TTLSeconds
		}
	}
	if s.Prerender.CacheTTL > 0 {
		return s.Prerender.CacheTTL
	}
	return 0
}

// Matches 判断 URL 是否命中本条规则（供 prerender 引擎预热通道复用）
func (r TTLRule) Matches(rawURL string) bool {
	return ttlRuleMatch(r.Pattern, rawURL)
}

// ttlRuleMatch 单条规则匹配；非法 pattern 一律不匹配（fail-safe，校验层已拦截）
func ttlRuleMatch(pattern, rawURL string) bool {
	if pattern == "" {
		return false
	}
	if strings.Contains(pattern, "*") {
		re, err := compileTTLPattern(pattern)
		if err != nil {
			return false
		}
		return re.MatchString(rawURL)
	}
	return strings.Contains(rawURL, pattern)
}

// compileTTLPattern 通配符 pattern → 正则（* → .*，其余 QuoteMeta）
func compileTTLPattern(pattern string) (*regexp.Regexp, error) {
	quoted := regexp.QuoteMeta(pattern)
	quoted = strings.ReplaceAll(quoted, regexp.QuoteMeta("*"), ".*")
	re, err := regexp.Compile(quoted)
	if err != nil {
		return nil, fmt.Errorf("invalid ttl pattern %q: %w", pattern, err)
	}
	return re, nil
}

// ValidateTTLRules TTL 规则校验（保存站点配置时调用）：
// 数量 ≤10；pattern ≤200 字符且不含空白/引号/反斜杠/控制符；ttl_seconds ∈ [60, 2592000]。
// 返回错误列表（空=通过）。
func ValidateTTLRules(rules []TTLRule) []string {
	var errs []string
	if len(rules) > 10 {
		errs = append(errs, fmt.Sprintf("ttl_rules 数量超限: %d > 10", len(rules)))
		return errs
	}
	for i, r := range rules {
		label := fmt.Sprintf("ttl_rules[%d]", i)
		if r.Pattern == "" {
			errs = append(errs, label+": pattern 不能为空")
			continue
		}
		if len(r.Pattern) > 200 {
			errs = append(errs, label+": pattern 超过 200 字符")
		}
		if strings.ContainsAny(r.Pattern, " \t\r\n\"'\\") ||
			strings.ContainsFunc(r.Pattern, func(rn rune) bool { return rn < 0x20 }) {
			errs = append(errs, label+": pattern 含非法字符（空白/引号/反斜杠/控制符）")
		}
		if strings.Contains(r.Pattern, "*") {
			if _, err := compileTTLPattern(r.Pattern); err != nil {
				errs = append(errs, label+": "+err.Error())
			}
		}
		if r.TTLSeconds < 60 || r.TTLSeconds > 2592000 {
			errs = append(errs, fmt.Sprintf("%s: ttl_seconds 需在 60..2592000，当前 %d", label, r.TTLSeconds))
		}
	}
	return errs
}
