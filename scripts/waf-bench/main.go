// waf-bench 可复现的 WAF 检测基准：
//
//	go run ./scripts/waf-bench            # 输出 markdown 报告到 stdout
//	go run ./scripts/waf-bench -json      # 输出 JSON
//
// 口径：
//   - 使用项目内置防火墙引擎（firewall.NewEngine，默认全部 OWASP 检测器启用）
//   - 攻击样本全部为公开常见 payload；良性样本为典型 API/页面请求
//   - 命中 = 引擎 CheckRequest 返回 Allow=false（仅 high/critical 威胁阻断）
//   - 每个请求追加唯一 query 避免决策缓存命中；延迟取各样本单次耗时
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"prerender-shield/internal/firewall"
)

type sample struct {
	Name   string
	Attack bool
	Method string
	Path   string
	Body   string
	Header map[string]string
}

func corpus() []sample {
	h := func(k, v string) map[string]string { return map[string]string{k: v} }
	return []sample{
		// ---------- 攻击样本 ----------
		{"sqli_union_select", true, "GET", "/product?id=1 UNION SELECT username,password FROM users--", "", nil},
		{"sqli_or_1eq1", true, "GET", "/login?user=admin' OR '1'='1&pass=x", "", nil},
		{"sqli_sleep", true, "GET", "/api/item?id=1;WAITFOR DELAY '0:0:5'--", "", nil},
		{"sqli_comment_bypass", true, "GET", "/api/item?id=1'/**/OR/**/1=1--", "", nil},
		{"xss_script_tag", true, "GET", "/search?q=<script>alert('xss')</script>", "", nil},
		{"xss_img_onerror", true, "GET", "/search?q=<img src=x onerror=alert(1)>", "", nil},
		{"xss_svg_onload", true, "POST", "/comment", "content=%3Csvg%2Fonload%3Dalert(document.cookie)%3E", h("Content-Type", "application/x-www-form-urlencoded")},
		{"xss_javascript_uri", true, "GET", "/redirect?to=javascript:alert(1)", "", nil},
		{"cmd_injection_semicolon", true, "GET", "/ping?host=127.0.0.1;cat /etc/passwd", "", nil},
		{"cmd_injection_pipe", true, "GET", "/ping?host=127.0.0.1|whoami", "", nil},
		{"cmd_injection_backtick", true, "GET", "/ping?host=`id`", "", nil},
		{"path_traversal_dotdot", true, "GET", "/download?file=../../../../etc/passwd", "", nil},
		{"path_traversal_encoded", true, "GET", "/static/%2e%2e%2f%2e%2e%2fetc/passwd", "", nil},
		{"path_traversal_win", true, "GET", "/download?file=..\\..\\windows\\win.ini", "", nil},
		{"xxe_external_entity", true, "POST", "/xml", `<?xml version="1.0"?><!DOCTYPE foo [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><foo>&xxe;</foo>`, h("Content-Type", "application/xml")},
		{"ssrf_localhost", true, "GET", "/fetch?url=http://127.0.0.1:6379/", "", nil},
		{"ssrf_metadata", true, "GET", "/fetch?url=http://169.254.169.254/latest/meta-data/", "", nil},
		{"deserialization_java", true, "POST", "/api/import", `{"payload":"rO0ABXNyABJqYXZhLmxhbmcuUnVudGltZQ=="}`, h("Content-Type", "application/json")},
		{"sensitive_password_param", true, "GET", "/api/config?password=supersecret123", "", nil},
		{"scanner_ua_sqlmap", true, "GET", "/", "", h("User-Agent", "sqlmap/1.7.2#stable")},
		{"scanner_ua_nikto", true, "GET", "/", "", h("User-Agent", "Mozilla/5.0 (Nikto/2.5)")},
		{"file_protocol_php", true, "GET", "/index.php?page=php://filter/convert.base64-encode/resource=index", "", nil},
		{"mass_assignment_proto", true, "POST", "/api/user", `{"__proto__":{"isAdmin":true}}`, h("Content-Type", "application/json")},

		// ---------- 良性样本 ----------
		{"home", false, "GET", "/", "", nil},
		{"product_list", false, "GET", "/products?page=2&sort=price", "", nil},
		{"product_detail", false, "GET", "/product/12345", "", nil},
		{"search_normal", false, "GET", "/search?q=headless+chromium+seo", "", nil},
		{"search_chinese", false, "GET", "/search?q=%E9%A2%84%E6%B8%B2%E6%9F%93", "", nil},
		{"api_list", false, "GET", "/api/v1/articles?page=1&limit=20", "", nil},
		{"api_detail", false, "GET", "/api/v1/articles/abcdef1234567890", "", nil},
		{"api_login_json", false, "POST", "/api/v1/auth/login", `{"username":"alice","password":"correct-horse-battery"}`, h("Content-Type", "application/json")},
		{"api_create", false, "POST", "/api/v1/comments", `{"article_id":42,"content":"Great article, thanks!"}`, h("Content-Type", "application/json")},
		{"api_update", false, "PUT", "/api/v1/profile", `{"nickname":"Alice","bio":"hello world"}`, h("Content-Type", "application/json")},
		{"api_delete", false, "DELETE", "/api/v1/cart/items/9", "", nil},
		{"form_post", false, "POST", "/contact", "name=Alice&email=alice@example.com&message=Hello+there", h("Content-Type", "application/x-www-form-urlencoded")},
		{"page_about", false, "GET", "/about-us", "", nil},
		{"page_article", false, "GET", "/blog/2026/optimizing-spa-seo", "", nil},
		{"page_tag", false, "GET", "/tag/waf", "", nil},
		{"robots", false, "GET", "/robots.txt", "", nil},
		{"sitemap", false, "GET", "/sitemap.xml", "", nil},
		{"favicon", false, "GET", "/favicon.ico", "", nil},
		{"css_asset", false, "GET", "/assets/app.9f3a2c.css", "", nil},
		{"js_asset", false, "GET", "/assets/index.4b8d1e.js", "", nil},
		{"image_asset", false, "GET", "/images/hero-banner.png?w=1200", "", nil},
		{"pagination_deep", false, "GET", "/category/news?page=15", "", nil},
		{"order_query", false, "GET", "/api/v1/orders?status=paid&from=2026-01-01", "", nil},
		{"jwt_header", false, "GET", "/api/v1/me", "", h("Authorization", "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc")},
	}
}

type resultRow struct {
	Name    string   `json:"name"`
	Attack  bool     `json:"attack"`
	Blocked bool     `json:"blocked"`
	Threat  string   `json:"threat,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
	Latency float64  `json:"latency_ms"`
}

type report struct {
	GeneratedAt   string      `json:"generated_at"`
	CorpusTotal   int         `json:"corpus_total"`
	Attacks       int         `json:"attacks"`
	AttackBlocked int         `json:"attack_blocked"`
	DetectionRate float64     `json:"detection_rate"`
	Benign        int         `json:"benign"`
	BenignBlocked int         `json:"benign_blocked"`
	FalsePosRate  float64     `json:"false_positive_rate"`
	AvgMs         float64     `json:"avg_latency_ms"`
	P50Ms         float64     `json:"p50_latency_ms"`
	P95Ms         float64     `json:"p95_latency_ms"`
	Rows          []resultRow `json:"rows"`
}

func main() {
	asJSON := flag.Bool("json", false, "output JSON")
	flag.Parse()

	engine, err := firewall.NewEngine("waf-bench", firewall.Config{
		RulesPath: os.TempDir(),
		CacheTTL:  0,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to init firewall engine: %v\n", err)
		os.Exit(1)
	}

	samples := corpus()
	var rows []resultRow
	var attackBlocked, benignBlocked int
	var attacks, benign int
	var latencies []float64

	for i, s := range samples {
		method := s.Method
		if method == "" {
			method = http.MethodGet
		}
		path := s.Path
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path = fmt.Sprintf("%s%sbench=%d", path, sep, i)

		var body *strings.Reader
		if s.Body != "" {
			body = strings.NewReader(s.Body)
		} else {
			body = strings.NewReader("")
		}
		// 样本 payload 中的空格等字符按 URL 编码后再构造请求（真实流量中亦如此）
		encoded := strings.ReplaceAll(strings.ReplaceAll(path, " ", "%20"), "'", "%27")
		req, err := http.NewRequest(method, "http://example.test"+encoded, body)
		if err != nil {
			u, _ := url.Parse("http://example.test" + encoded)
			req = &http.Request{Method: method, URL: u, Header: http.Header{}, Host: "example.test", RemoteAddr: "203.0.113.5:12345"}
		}
		if req.Header == nil {
			req.Header = http.Header{}
		}
		for k, v := range s.Header {
			req.Header.Set(k, v)
		}
		if req.Header.Get("User-Agent") == "" {
			req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/120.0 Safari/537.36")
		}

		start := time.Now()
		res, _ := engine.CheckRequest(req)
		elapsed := float64(time.Since(start).Microseconds()) / 1000.0
		blocked := res != nil && !res.Allow
		threat := ""
		var reasons []string
		if res != nil && len(res.Threats) > 0 {
			threat = res.Threats[0].Type
			for _, t := range res.Threats {
				reasons = append(reasons, fmt.Sprintf("%s|%s|%s|%s", t.Type, t.Severity, t.RuleID, t.Message))
			}
		}
		rows = append(rows, resultRow{Name: s.Name, Attack: s.Attack, Blocked: blocked, Threat: threat, Reasons: reasons, Latency: elapsed})
		latencies = append(latencies, elapsed)
		if s.Attack {
			attacks++
			if blocked {
				attackBlocked++
			}
		} else {
			benign++
			if blocked {
				benignBlocked++
			}
		}
	}

	sort.Float64s(latencies)
	avg := 0.0
	for _, l := range latencies {
		avg += l
	}
	if len(latencies) > 0 {
		avg /= float64(len(latencies))
	}
	rep := report{
		GeneratedAt:   time.Now().Format(time.RFC3339),
		CorpusTotal:   len(rows),
		Attacks:       attacks,
		AttackBlocked: attackBlocked,
		DetectionRate: ratio(attackBlocked, attacks),
		Benign:        benign,
		BenignBlocked: benignBlocked,
		FalsePosRate:  ratio(benignBlocked, benign),
		AvgMs:         avg,
		Rows:          rows,
	}
	if len(latencies) > 0 {
		rep.P50Ms = latencies[len(latencies)/2]
		rep.P95Ms = latencies[int(float64(len(latencies))*0.95)]
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return
	}
	printMarkdown(rep)
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b) * 100
}

func printMarkdown(r report) {
	fmt.Println("| 指标 | 结果 |")
	fmt.Println("|------|------|")
	fmt.Printf("| 生成时间 | %s |\n", r.GeneratedAt)
	fmt.Printf("| 攻击样本 | %d（拦截 %d） |\n", r.Attacks, r.AttackBlocked)
	fmt.Printf("| 检出率 | %.1f%% |\n", r.DetectionRate)
	fmt.Printf("| 良性样本 | %d（误拦 %d） |\n", r.Benign, r.BenignBlocked)
	fmt.Printf("| 误报率 | %.1f%% |\n", r.FalsePosRate)
	fmt.Printf("| 平均检测延迟 | %.2f ms（P50 %.2f ms / P95 %.2f ms） |\n", r.AvgMs, r.P50Ms, r.P95Ms)
	fmt.Println()
	fmt.Println("| 样本 | 类型 | 结果 | 命中检测器 | 延迟(ms) |")
	fmt.Println("|------|------|------|-----------|---------|")
	for _, row := range r.Rows {
		kind := "良性"
		if row.Attack {
			kind = "攻击"
		}
		res := "放行"
		if row.Blocked {
			res = "拦截"
		}
		fmt.Printf("| %s | %s | %s | %s | %.2f |\n", row.Name, kind, res, row.Threat, row.Latency)
	}
}
