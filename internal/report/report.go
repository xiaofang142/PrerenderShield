// Package report 生成防护报告与周报/月报（SL-73 / SL-74）。
// 报告类型：overview（防护总览）、site（站点防护）、attack_logs（攻击检测日志分析）、node（节点状态）。
package report

import (
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"prerender-shield/internal/models"
)

// Section 报告小节（键值对行）
type Section struct {
	Title string      `json:"title"`
	Rows  [][2]string `json:"rows"`
}

// Report 报告数据
type Report struct {
	Type        string    `json:"type"`
	Title       string    `json:"title"`
	SiteID      string    `json:"site_id,omitempty"`
	Period      string    `json:"period,omitempty"` // weekly | monthly | custom
	GeneratedAt time.Time `json:"generated_at"`
	Sections    []Section `json:"sections"`
}

// Types 支持的报告类型
func Types() []map[string]string {
	return []map[string]string{
		{"type": "overview", "name": "防护总览"},
		{"type": "site", "name": "站点防护"},
		{"type": "attack_logs", "name": "攻击检测日志分析"},
		{"type": "node", "name": "节点状态"},
	}
}

// ValidType 校验报告类型
func ValidType(t string) bool {
	switch t {
	case "overview", "site", "attack_logs", "node":
		return true
	}
	return false
}

// Generate 根据访问日志生成指定类型报告
func Generate(typ, siteID string, logs []models.AccessLog, now time.Time) Report {
	if !ValidType(typ) {
		typ = "overview"
	}
	rep := Report{Type: typ, SiteID: siteID, GeneratedAt: now, Title: typeTitle(typ)}
	total, blocked, challenged, allowed := 0, 0, 0, 0
	rules := map[string]int{}
	ips := map[string]int{}
	paths := map[string]int{}
	for _, l := range logs {
		total++
		switch l.Action {
		case "block", "redirect":
			blocked++
		case "challenge":
			challenged++
			blocked++ // 挑战视为拦截类
		default:
			allowed++
		}
		if l.RuleID != "" && l.Action != "allow" && l.Action != "" {
			rules[l.RuleID]++
		}
		if l.IPAddress != "" {
			ips[l.IPAddress]++
		}
		if l.RequestPath != "" {
			paths[l.RequestPath]++
		}
	}
	rate := 0.0
	if total > 0 {
		rate = float64(blocked) * 100 / float64(total)
	}

	rep.Sections = append(rep.Sections, Section{Title: "请求与拦截", Rows: [][2]string{
		{"统计请求数", fmt.Sprintf("%d", total)},
		{"拦截/挑战数", fmt.Sprintf("%d", blocked)},
		{"挑战数", fmt.Sprintf("%d", challenged)},
		{"放行数", fmt.Sprintf("%d", allowed)},
		{"拦截率", fmt.Sprintf("%.2f%%", rate)},
		{"独立 IP 数", fmt.Sprintf("%d", len(ips))},
	}})

	if typ == "attack_logs" || typ == "overview" {
		rep.Sections = append(rep.Sections, Section{Title: "攻击类型 TOP", Rows: topPairs(rules, 10)})
		rep.Sections = append(rep.Sections, Section{Title: "攻击来源 IP TOP", Rows: topPairs(ips, 10)})
	}
	if typ == "site" || typ == "overview" {
		rep.Sections = append(rep.Sections, Section{Title: "热门路径 TOP", Rows: topPairs(paths, 10)})
	}
	if typ == "node" || typ == "overview" {
		rep.Sections = append(rep.Sections, Section{Title: "节点状态", Rows: [][2]string{
			{"报告生成时间", now.Format("2006-01-02 15:04:05")},
			{"时间范围", rangeOf(logs)},
			{"数据来源", "WAF 访问日志（Redis）"},
		}})
	}
	return rep
}

func typeTitle(t string) string {
	switch t {
	case "site":
		return "站点防护报告"
	case "attack_logs":
		return "攻击检测日志分析报告"
	case "node":
		return "节点状态报告"
	default:
		return "防护总览报告"
	}
}

func rangeOf(logs []models.AccessLog) string {
	if len(logs) == 0 {
		return "无数据"
	}
	minT, maxT := logs[0].CreatedAt, logs[0].CreatedAt
	for _, l := range logs[1:] {
		if l.CreatedAt.Before(minT) {
			minT = l.CreatedAt
		}
		if l.CreatedAt.After(maxT) {
			maxT = l.CreatedAt
		}
	}
	return minT.Format("2006-01-02 15:04") + " ~ " + maxT.Format("2006-01-02 15:04")
}

func topPairs(m map[string]int, n int) [][2]string {
	type kv struct {
		k string
		v int
	}
	arr := make([]kv, 0, len(m))
	for k, v := range m {
		arr = append(arr, kv{k, v})
	}
	sort.Slice(arr, func(i, j int) bool {
		if arr[i].v != arr[j].v {
			return arr[i].v > arr[j].v
		}
		return arr[i].k < arr[j].k
	})
	if len(arr) > n {
		arr = arr[:n]
	}
	out := make([][2]string, 0, len(arr))
	for _, x := range arr {
		out = append(out, [2]string{x.k, fmt.Sprintf("%d", x.v)})
	}
	if len(out) == 0 {
		out = append(out, [2]string{"—", "0"})
	}
	return out
}

// RenderHTML 输出可直接打印/另存的 HTML 报告（PDF 可通过浏览器打印导出）
func RenderHTML(rep Report) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><title>" + html.EscapeString(rep.Title) + "</title>")
	b.WriteString("<style>body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;max-width:900px;margin:32px auto;padding:0 20px;color:#111}h1{font-size:24px}h2{font-size:17px;margin-top:28px;border-bottom:1px solid #e5e7eb;padding-bottom:6px}table{width:100%;border-collapse:collapse;margin-top:8px}td,th{border:1px solid #e5e7eb;padding:8px 10px;text-align:left;font-size:14px}th{background:#f9fafb}.meta{color:#6b7280;font-size:13px}</style></head><body>")
	b.WriteString("<h1>" + html.EscapeString(rep.Title) + "</h1>")
	b.WriteString(fmt.Sprintf("<p class=\"meta\">站点：%s ｜ 生成时间：%s</p>", html.EscapeString(orDash(rep.SiteID)), rep.GeneratedAt.Format("2006-01-02 15:04:05")))
	for _, sec := range rep.Sections {
		b.WriteString("<h2>" + html.EscapeString(sec.Title) + "</h2><table><tbody>")
		for _, row := range sec.Rows {
			b.WriteString("<tr><td>" + html.EscapeString(row[0]) + "</td><td>" + html.EscapeString(row[1]) + "</td></tr>")
		}
		b.WriteString("</tbody></table>")
	}
	b.WriteString("</body></html>")
	return b.String()
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "全部站点"
	}
	return s
}

// PeriodWindow 返回周报/月报的时间窗口
func PeriodWindow(period string, now time.Time) (start, end time.Time, ok bool) {
	switch strings.ToLower(period) {
	case "weekly":
		// 上一个自然周（周一 00:00 ~ 下周一 00:00）
		weekday := int(now.Weekday())
		if weekday == 0 {
			weekday = 7
		}
		thisMonday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, -(weekday - 1))
		return thisMonday.AddDate(0, 0, -7), thisMonday, true
	case "monthly":
		first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		return first.AddDate(0, -1, 0), first, true
	}
	return now, now, false
}

// FilterLogs 按时间窗口过滤日志
func FilterLogs(logs []models.AccessLog, start, end time.Time) []models.AccessLog {
	out := make([]models.AccessLog, 0, len(logs))
	for _, l := range logs {
		if !l.CreatedAt.Before(start) && l.CreatedAt.Before(end) {
			out = append(out, l)
		}
	}
	return out
}
