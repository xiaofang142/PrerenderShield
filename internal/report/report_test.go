package report

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"prerender-shield/internal/models"
)

func sampleLogs(now time.Time) []models.AccessLog {
	return []models.AccessLog{
		{SiteID: "s1", IPAddress: "1.1.1.1", Method: "GET", RequestPath: "/a", StatusCode: 200, Action: "allow", CreatedAt: now},
		{SiteID: "s1", IPAddress: "2.2.2.2", Method: "GET", RequestPath: "/login", StatusCode: 403, Action: "block", RuleID: "ip_blacklist", CreatedAt: now},
		{SiteID: "s1", IPAddress: "2.2.2.2", Method: "POST", RequestPath: "/api", StatusCode: 403, Action: "challenge", RuleID: "rulepack", CreatedAt: now},
	}
}

func TestGenerateAndHTML(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, typ := range []string{"overview", "site", "attack_logs", "node"} {
		rep := Generate(typ, "s1", sampleLogs(now), now)
		if rep.Type != typ || len(rep.Sections) == 0 {
			t.Fatalf("invalid report for %s: %+v", typ, rep)
		}
		html := RenderHTML(rep)
		if !strings.Contains(html, "<table>") || strings.Contains(html, "<script>") {
			t.Fatalf("html malformed: %s", html[:80])
		}
	}
	// HTML 转义
	rep := Generate("attack_logs", "<b>x</b>", sampleLogs(now), now)
	if html := RenderHTML(rep); strings.Contains(html, "<b>x</b>") {
		t.Fatal("site id not escaped")
	}
	if ValidType("bad") || len(Types()) != 4 {
		t.Fatal("type registry wrong")
	}
}

type memStore struct{ m map[string]string }

func (s *memStore) Get(k string) (string, error) {
	if v, ok := s.m[k]; ok {
		return v, nil
	}
	return "", nil
}
func (s *memStore) Set(k string, v interface{}, ttl time.Duration) error {
	if b, ok := v.(string); ok {
		s.m[k] = b
	}
	return nil
}

func TestPeriodicRunnerOnceAndWebhook(t *testing.T) {
	var hooks int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hooks, 1)
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["event"] != "report.periodic" {
			t.Errorf("unexpected webhook body: %v", body)
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	now := time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC) // 周一 → 上周窗口
	store := &memStore{m: map[string]string{}}
	runner := &PeriodicRunner{
		Store: store, Sites: func() []string { return []string{"s1"} },
		Fetch: func(siteID string) ([]models.AccessLog, error) {
			return []models.AccessLog{{SiteID: siteID, Action: "block", CreatedAt: now.AddDate(0, 0, -3)}}, nil
		},
		Webhook: srv.URL, Weekly: true, Monthly: true, Now: func() time.Time { return now },
	}
	out, err := runner.RunOnce()
	if err != nil || len(out) != 2 {
		t.Fatalf("expected weekly+monthly reports: n=%d err=%v", len(out), err)
	}
	if atomic.LoadInt32(&hooks) != 2 {
		t.Fatalf("webhook not called: %d", hooks)
	}
	// 幂等：再次运行跳过
	out2, _ := runner.RunOnce()
	if len(out2) != 0 {
		t.Fatalf("periodic reports not deduped: %d", len(out2))
	}
	start, end, ok := PeriodWindow("weekly", now)
	if !ok || end.Sub(start) != 7*24*time.Hour {
		t.Fatalf("weekly window wrong: %v %v", start, end)
	}
}
