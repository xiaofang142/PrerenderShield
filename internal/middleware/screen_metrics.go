package middleware

import (
	"time"

	"github.com/gin-gonic/gin"

	"prerender-shield/internal/screen"
)

const (
	// ContextKeyWafBlocked 标记当前请求是否被 WAF 拦截
	ContextKeyWafBlocked = "screen_waf_blocked"
	// ContextKeyWafRuleID 触发拦截的规则 ID
	ContextKeyWafRuleID = "screen_waf_rule_id"
	// ContextKeyWafReason 触发拦截的原因
	ContextKeyWafReason = "screen_waf_reason"
)

// ScreenMetricsMiddleware 采集站点请求指标，写入 WAF 大屏实时采集器。
// 必须挂载在 WAF 中间件之前，以便无论请求放行还是拦截都能被统计。
func ScreenMetricsMiddleware(siteID string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		blocked := c.GetBool(ContextKeyWafBlocked)
		ruleID, hasRule := c.Get(ContextKeyWafRuleID)
		reason, _ := c.Get(ContextKeyWafReason)
		status := c.Writer.Status()
		// 未显式标记但返回 403 且带有 WAF 规则上下文时按拦截统计（兜底）
		if !blocked && status == 403 && hasRule {
			blocked = true
		}
		size := int64(c.Writer.Size())
		if size < 0 {
			size = 0
		}
		ruleStr, _ := ruleID.(string)
		reasonStr, _ := reason.(string)
		screen.Default.Record(screen.RequestEvent{
			SiteID:    siteID,
			IP:        c.ClientIP(),
			Method:    c.Request.Method,
			Path:      c.Request.URL.Path,
			UserAgent: c.Request.UserAgent(),
			Status:    status,
			Bytes:     size,
			Blocked:   blocked,
			RuleID:    ruleStr,
			Reason:    reasonStr,
			Time:      time.Now(),
		})
	}
}
