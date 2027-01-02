package screen

import (
	"testing"
	"time"

	"prerender-shield/internal/models"
)

func TestParseUserAgentAndDimensions(t *testing.T) {
	b, o, d := ParseUserAgent("Mozilla/5.0 (Windows NT 10.0) AppleWebKit Chrome/120.0 Safari/537.36")
	if b != "Chrome" || o != "Windows" || d != "Desktop" {
		t.Fatalf("ua parse = %s/%s/%s", b, o, d)
	}
	b, o, d = ParseUserAgent("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0) Mobile/15E148 Safari/604.1")
	if b != "Safari" || o != "iOS" || d != "Mobile" {
		t.Fatalf("iphone parse = %s/%s/%s", b, o, d)
	}
	now := time.Now()
	logs := []models.AccessLog{
		{Method: "GET", RequestPath: "/a", StatusCode: 200, Action: "allow", UserAgent: "Chrome/120 Windows", CreatedAt: now},
		{Method: "GET", RequestPath: "/a", StatusCode: 404, Action: "allow", UserAgent: "Chrome/120 Windows", CreatedAt: now},
		{Method: "POST", RequestPath: "/login", StatusCode: 403, Action: "block", RuleID: "ip_blacklist", UserAgent: "curl/8", CreatedAt: now},
	}
	ds := ComputeDimensions(logs)
	if ds.Total != 3 || len(ds.TopPaths) == 0 || ds.TopPaths[0].Name != "/a" || ds.TopPaths[0].Value != 2 {
		t.Fatalf("dimensions wrong: %+v", ds)
	}
	if len(ds.StatusClasses) != 2 {
		t.Fatalf("status classes = %+v", ds.StatusClasses)
	}
	events := BuildEvents(logs, 10)
	if len(events) != 1 || events[0].RuleID != "ip_blacklist" || events[0].Action != "block" {
		t.Fatalf("events wrong: %+v", events)
	}
}
