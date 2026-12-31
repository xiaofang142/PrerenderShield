package controllers

import (
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"prerender-shield/internal/models"
)

// APIAuditItem 单个 API 端点的审计聚合结果（WAF-06）
type APIAuditItem struct {
	Endpoint      string   `json:"endpoint"`
	Methods       []string `json:"methods"`
	Requests      int      `json:"requests"`
	Blocked       int      `json:"blocked"`
	Errors4xx     int      `json:"errors_4xx"`
	Errors5xx     int      `json:"errors_5xx"`
	SensitiveHits int      `json:"sensitive_hits"`
	ErrorRate     float64  `json:"error_rate"`
	LastSeen      int64    `json:"last_seen"`
}

// APIAuditSummary 汇总指标
type APIAuditSummary struct {
	Requests      int     `json:"requests"`
	Endpoints     int     `json:"endpoints"`
	Blocked       int     `json:"blocked"`
	SensitiveHits int     `json:"sensitive_hits"`
	ErrorRate     float64 `json:"error_rate"`
}

// APIAuditReport API 审计报告
type APIAuditReport struct {
	Items   []APIAuditItem  `json:"items"`
	Summary APIAuditSummary `json:"summary"`
	Window  int             `json:"window"` // 纳入统计的请求条数（已排除静态资源）
}

var (
	apiAuditStaticExt = regexp.MustCompile(`(?i)\.(js|css|png|jpe?g|gif|svg|ico|webp|woff2?|ttf|eot|map|txt|xml|html?)$`)
	apiAuditUUID      = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	apiAuditHex       = regexp.MustCompile(`(?i)^[0-9a-f]{16,}$`)
	apiAuditDigits    = regexp.MustCompile(`^\d+$`)
	apiAuditSlug      = regexp.MustCompile(`^[0-9a-fA-F]{8,}$`)
)

// NormalizeAPIPath 归一化请求路径：去 query/fragment，动态段替换为 {id}/{uuid}，用于端点聚合
func NormalizeAPIPath(raw string) string {
	p := raw
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if p == "" {
		return "/"
	}
	segments := strings.Split(p, "/")
	out := make([]string, 0, len(segments))
	for _, seg := range segments {
		switch {
		case seg == "":
			out = append(out, seg)
		case apiAuditUUID.MatchString(seg):
			out = append(out, "{uuid}")
		case apiAuditDigits.MatchString(seg):
			out = append(out, "{id}")
		case apiAuditHex.MatchString(seg):
			out = append(out, "{hex}")
		case apiAuditSlug.MatchString(seg) && len(seg) >= 16:
			out = append(out, "{id}")
		default:
			out = append(out, seg)
		}
	}
	norm := strings.Join(out, "/")
	if norm == "" {
		return "/"
	}
	return norm
}

// isAPIEndpointPath 判断路径是否纳入 API 审计：排除静态资源，保留 /api /graphql /rest 等与普通路由
func isAPIEndpointPath(norm string) bool {
	if norm == "/" || apiAuditStaticExt.MatchString(norm) {
		return false
	}
	return true
}

// AggregateAPIAudit 将访问日志聚合为 API 端点审计报告
func AggregateAPIAudit(logs []models.AccessLog) APIAuditReport {
	type acc struct {
		item    APIAuditItem
		methods map[string]struct{}
	}
	byPath := map[string]*acc{}
	totalRequests, totalBlocked, totalSensitive, totalErrors := 0, 0, 0, 0

	for _, l := range logs {
		n := NormalizeAPIPath(l.RequestPath)
		if !isAPIEndpointPath(n) {
			continue
		}
		a, ok := byPath[n]
		if !ok {
			a = &acc{item: APIAuditItem{Endpoint: n}, methods: map[string]struct{}{}}
			byPath[n] = a
		}
		a.item.Requests++
		totalRequests++
		if l.Method != "" {
			a.methods[strings.ToUpper(l.Method)] = struct{}{}
		}
		blocked := l.Action == "block" || strings.HasPrefix(l.RuleID, "ip_") || l.StatusCode == http.StatusForbidden
		if blocked {
			a.item.Blocked++
			totalBlocked++
		}
		if l.StatusCode >= 500 {
			a.item.Errors5xx++
			totalErrors++
		} else if l.StatusCode >= 400 && l.StatusCode != http.StatusForbidden {
			a.item.Errors4xx++
			totalErrors++
		}
		reason := strings.ToLower(l.RuleID + " " + l.Reason)
		if strings.Contains(reason, "sensitive") || strings.Contains(l.RuleID, "sensitive") {
			a.item.SensitiveHits++
			totalSensitive++
		}
		if ts := l.CreatedAt.Unix(); ts > a.item.LastSeen {
			a.item.LastSeen = ts
		}
	}

	items := make([]APIAuditItem, 0, len(byPath))
	for _, a := range byPath {
		it := a.item
		for m := range a.methods {
			it.Methods = append(it.Methods, m)
		}
		sort.Strings(it.Methods)
		errs := it.Errors4xx + it.Errors5xx + it.Blocked
		if it.Requests > 0 {
			it.ErrorRate = float64(errs) / float64(it.Requests)
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Requests != items[j].Requests {
			return items[i].Requests > items[j].Requests
		}
		return items[i].Endpoint < items[j].Endpoint
	})

	summary := APIAuditSummary{
		Requests:      totalRequests,
		Endpoints:     len(items),
		Blocked:       totalBlocked,
		SensitiveHits: totalSensitive,
	}
	if totalRequests > 0 {
		summary.ErrorRate = float64(totalErrors) / float64(totalRequests)
	}
	return APIAuditReport{Items: items, Summary: summary, Window: totalRequests}
}

// GetAPIAudit 返回站点访问日志聚合出的 API 端点清单与异常统计（WAF-06）
func (c *FirewallController) GetAPIAudit(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	limit := 1000
	if s := ctx.Query("limit"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v > 0 && v <= 5000 {
			limit = v
		}
	}
	logs, _, err := c.wafRepo.GetAccessLogs(siteID, 1, limit)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to load access logs"})
		return
	}
	report := AggregateAPIAudit(logs)
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": report})
}

// GetTrend 返回近 24 小时访问趋势（按小时聚合成功/阻断/错误），用于 API 审计与控制台图表（WAF-06）
func (c *FirewallController) GetTrend(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	logs, _, err := c.wafRepo.GetAccessLogs(siteID, 1, 2000)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to load access logs"})
		return
	}
	type bucket struct {
		Hour      int64 `json:"hour"`
		Total     int   `json:"total"`
		Blocked   int   `json:"blocked"`
		Errors    int   `json:"errors"`
		Sensitive int   `json:"sensitive"`
	}
	cutoff := time.Now().Add(-24 * time.Hour).Unix()
	buckets := map[int64]*bucket{}
	for _, l := range logs {
		ts := l.CreatedAt.Unix()
		if ts < cutoff {
			continue
		}
		h := ts - ts%3600
		b, ok := buckets[h]
		if !ok {
			b = &bucket{Hour: h}
			buckets[h] = b
		}
		b.Total++
		if l.Action == "block" || l.StatusCode == http.StatusForbidden {
			b.Blocked++
		}
		if l.StatusCode >= 400 && l.StatusCode != http.StatusForbidden {
			b.Errors++
		}
		if strings.Contains(strings.ToLower(l.RuleID+l.Reason), "sensitive") {
			b.Sensitive++
		}
	}
	out := make([]bucket, 0, len(buckets))
	for _, b := range buckets {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hour < out[j].Hour })
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{"points": out}})
}
