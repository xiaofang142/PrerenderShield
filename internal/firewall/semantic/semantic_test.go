package semantic

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestAnalyze_SQLiSemanticFeatures(t *testing.T) {
	attacks := map[string]string{
		"1 OR 1=1":                           "sqli_tautology",
		"admin' OR '1'='1":                   "sqli_tautology",
		"1'/**/OR/**/1=1--":                  "sqli_tautology",
		"1 UNION SELECT username FROM users": "sqli_union",
		"1 union all select 1,2,3":           "sqli_union",
		"1; DROP TABLE users":                "sqli_stacked",
		"1; WAITFOR DELAY '0:0:5'":           "sqli_time",
		"1 AND SLEEP(5)":                     "sqli_time",
		"1 OR pg_sleep(3)":                   "sqli_time",
		"1 AND BENCHMARK(1000000,MD5('a'))":  "sqli_time",
		"1 AND LOAD_FILE('/etc/passwd')":     "sqli_file",
		"1 INTO OUTFILE '/tmp/x'":            "sqli_file",
		"127.0.0.1; cat /etc/passwd":         "cmd_injection",
		"127.0.0.1 | whoami":                 "cmd_injection",
		"$(id)":                              "cmd_injection",
	}
	for input, wantCat := range attacks {
		r := Analyze(input)
		if !r.Malicious {
			t.Errorf("Analyze(%q) = benign, want %s", input, wantCat)
			continue
		}
		if r.Category != wantCat {
			t.Errorf("Analyze(%q) category = %s, want %s", input, r.Category, wantCat)
		}
	}
}

func TestAnalyze_BenignInputs(t *testing.T) {
	benign := []string{
		"alice",
		"Great article, thanks!",
		"2026-12-31",
		"47",
		"headless chromium seo",
		"price asc",
		"https://example.com/path?a=1&b=2",
		"user@example.com",
		"1,2,3,4",
	}
	for _, input := range benign {
		if r := Analyze(input); r.Malicious {
			t.Errorf("Analyze(%q) flagged as %s (%s)", input, r.Category, r.Reason)
		}
	}
}

func TestDetector_Integration(t *testing.T) {
	d := NewDetector()
	if d.Name() != "semantic-poc" {
		t.Fatalf("unexpected name %q", d.Name())
	}
	// URL query 命中
	q := url.Values{"id": {"1 UNION SELECT password FROM users"}}
	req := httptest.NewRequest(http.MethodGet, "/item?"+q.Encode(), nil)
	th, err := d.Detect(req)
	if err != nil || len(th) != 1 || th[0].Type != "semantic_sqli_union" || th[0].Severity != "high" {
		t.Fatalf("query detection wrong: %+v err=%v", th, err)
	}
	// 良性请求不误报
	req2 := httptest.NewRequest(http.MethodGet, "/products?page=2&sort=price", nil)
	th2, _ := d.Detect(req2)
	if len(th2) != 0 {
		t.Fatalf("benign request flagged: %+v", th2)
	}
}
