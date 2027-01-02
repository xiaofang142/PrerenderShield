package screen

import (
	"sort"
	"strings"

	"prerender-shield/internal/models"
)

// KV 维度计数项
type KV struct {
	Name  string `json:"name"`
	Value int64  `json:"value"`
}

// DimensionStats 高级流量统计维度（SL-70）
type DimensionStats struct {
	Total         int64 `json:"total"`
	Browsers      []KV  `json:"browsers"`
	OS            []KV  `json:"os"`
	Devices       []KV  `json:"devices"`
	TopPaths      []KV  `json:"top_paths"`
	StatusClasses []KV  `json:"status_classes"`
	Methods       []KV  `json:"methods"`
	Actions       []KV  `json:"actions"`
}

// ParseUserAgent 轻量 UA 解析：浏览器 / 操作系统 / 设备类型
func ParseUserAgent(ua string) (browser, osName, device string) {
	l := strings.ToLower(ua)
	browser, osName, device = "Other", "Other", "Desktop"
	switch {
	case strings.Contains(l, "edg/"):
		browser = "Edge"
	case strings.Contains(l, "chrome/") && !strings.Contains(l, "chromium"):
		browser = "Chrome"
	case strings.Contains(l, "firefox/"):
		browser = "Firefox"
	case strings.Contains(l, "safari/") && !strings.Contains(l, "chrome"):
		browser = "Safari"
	case strings.Contains(l, "bot") || strings.Contains(l, "spider") || strings.Contains(l, "crawler"):
		browser = "Bot"
	}
	switch {
	case strings.Contains(l, "iphone") || strings.Contains(l, "ipad") || strings.Contains(l, "ipod"):
		osName, device = "iOS", "Mobile"
	case strings.Contains(l, "android"):
		osName, device = "Android", "Mobile"
	case strings.Contains(l, "harmony") || strings.Contains(l, "openharmony"):
		osName, device = "HarmonyOS", "Mobile"
	case strings.Contains(l, "windows"):
		osName = "Windows"
	case strings.Contains(l, "mac os") || strings.Contains(l, "macintosh"):
		osName = "macOS"
	case strings.Contains(l, "linux"):
		osName = "Linux"
	}
	if browser == "Bot" {
		device = "Bot"
	}
	return
}

func sortedKV(m map[string]int64, limit int) []KV {
	out := make([]KV, 0, len(m))
	for k, v := range m {
		out = append(out, KV{Name: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		return out[i].Name < out[j].Name
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ComputeDimensions 从访问日志聚合多维度统计（SL-70）
func ComputeDimensions(logs []models.AccessLog) DimensionStats {
	ds := DimensionStats{Total: int64(len(logs))}
	browsers, oses, devices, paths, statuses, methods, actions := map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}, map[string]int64{}
	for _, l := range logs {
		b, o, d := ParseUserAgent(l.UserAgent)
		browsers[b]++
		oses[o]++
		devices[d]++
		if l.RequestPath != "" {
			paths[l.RequestPath]++
		}
		class := "other"
		switch {
		case l.StatusCode >= 500:
			class = "5xx"
		case l.StatusCode >= 400:
			class = "4xx"
		case l.StatusCode >= 300:
			class = "3xx"
		case l.StatusCode >= 200:
			class = "2xx"
		}
		statuses[class]++
		if l.Method != "" {
			methods[l.Method]++
		}
		if l.Action != "" {
			actions[l.Action]++
		}
	}
	ds.Browsers = sortedKV(browsers, 10)
	ds.OS = sortedKV(oses, 10)
	ds.Devices = sortedKV(devices, 5)
	ds.TopPaths = sortedKV(paths, 15)
	ds.StatusClasses = sortedKV(statuses, 6)
	ds.Methods = sortedKV(methods, 8)
	ds.Actions = sortedKV(actions, 8)
	return ds
}

// EventItem 实时安全事件（SL-72）
type EventItem struct {
	Time    string `json:"time"`
	SiteID  string `json:"site_id"`
	IP      string `json:"ip"`
	Country string `json:"country,omitempty"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Action  string `json:"action"`
	RuleID  string `json:"rule_id"`
	Reason  string `json:"reason"`
	Status  int    `json:"status"`
	JA4     string `json:"ja4,omitempty"`
}

// BuildEvents 从访问日志提取最近的拦截类事件流（SL-72）
func BuildEvents(logs []models.AccessLog, limit int) []EventItem {
	items := make([]EventItem, 0, len(logs))
	for _, l := range logs {
		if l.Action == "allow" || l.Action == "" {
			continue
		}
		items = append(items, EventItem{
			Time: l.CreatedAt.Format("2006-01-02 15:04:05"), SiteID: l.SiteID, IP: l.IPAddress,
			Country: l.Country, Method: l.Method, Path: l.RequestPath, Action: l.Action,
			RuleID: l.RuleID, Reason: l.Reason, Status: l.StatusCode, JA4: l.JA4,
		})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Time > items[j].Time })
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}
