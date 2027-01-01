package screen

import (
	"context"
	"fmt"
	"testing"
	"time"

	"prerender-shield/internal/config"
	"prerender-shield/internal/services"
)

// ─── 测试替身 ───

type fakeStore struct {
	hours       map[int64]map[string]string
	legacyHours map[int64]map[string]string
	ips         map[int64]int64
	attacks     []AttackRecord
	siteAttacks map[string][]AttackRecord
	kv          map[string]string
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		hours:       map[int64]map[string]string{},
		legacyHours: map[int64]map[string]string{},
		ips:         map[int64]int64{},
		siteAttacks: map[string][]AttackRecord{},
		kv:          map[string]string{},
	}
}

func (f *fakeStore) GetHour(_ context.Context, hour int64) (map[string]string, error) {
	return f.hours[hour], nil
}
func (f *fakeStore) GetLegacyHour(_ context.Context, hour int64) (map[string]string, error) {
	return f.legacyHours[hour], nil
}
func (f *fakeStore) UniqueIPsHour(_ context.Context, hour int64) (int64, error) {
	return f.ips[hour], nil
}
func (f *fakeStore) UniqueIPs(_ context.Context, hours []int64) (int64, error) {
	var sum int64
	for _, h := range hours {
		sum += f.ips[h]
	}
	return sum, nil
}
func (f *fakeStore) RecentAttacks(_ context.Context, limit int64) ([]AttackRecord, error) {
	if int64(len(f.attacks)) > limit {
		return f.attacks[:limit], nil
	}
	return f.attacks, nil
}
func (f *fakeStore) SiteAttacks(_ context.Context, siteID string, limit int64) ([]AttackRecord, error) {
	list := f.siteAttacks[siteID]
	if int64(len(list)) > limit {
		list = list[:limit]
	}
	return list, nil
}
func (f *fakeStore) Get(_ context.Context, key string) (string, error) { return f.kv[key], nil }

type fakeVisits struct {
	stats  []map[string]interface{}
	pv     int64
	uv     int64
	ip     int64
	prevUV int64
	prevIP int64
	calls  int
}

func (f *fakeVisits) GetVisitStats(string, time.Time, time.Time) ([]map[string]interface{}, error) {
	return f.stats, nil
}
func (f *fakeVisits) GetAccessStats(time.Time, time.Time) (int64, int64, int64) {
	f.calls++
	if f.calls == 1 {
		return f.pv, f.uv, f.ip
	}
	return 0, f.prevUV, f.prevIP
}

// ─── 纯函数测试 ───

func TestClassifyAttack(t *testing.T) {
	cases := []struct {
		rule, reason, want string
	}{
		{"rule-sql-1", "SQL Injection detected", "sql"},
		{"rule-xss-1", "OWASP threat: xss - XSS Detection", "xss"},
		{"cc-rule-1", "Rate limit exceeded", "cc"},
		{"ip_blacklist", "IP is in blacklist", "blacklist"},
		{"geoip_block", "Country is blocked: RU", "geoip"},
		{"path_traversal", "Path traversal detected", "traversal"},
		{"owasp-a03", "Command Injection attempt", "injection"},
		{"xxe-001", "XML Entity Declaration", "xxe"},
		{"ua-002", "Malicious Scanner", "scanner"},
		{"custom-1", "custom_rule matched", "custom"},
		{"unknown", "something strange", "other"},
	}
	for _, c := range cases {
		if got := ClassifyAttack(c.rule, c.reason); got != c.want {
			t.Errorf("ClassifyAttack(%q,%q)=%q want %q", c.rule, c.reason, got, c.want)
		}
	}
}

func TestResolveRange(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 31, 12, 30, 0, 0, loc)

	start, end, key, err := ResolveRange("", "", "", now)
	if err != nil || key != "today" {
		t.Fatalf("today resolve failed: %v %s", err, key)
	}
	if !start.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, loc)) || !end.Equal(now) {
		t.Errorf("unexpected today range: %v ~ %v", start, end)
	}

	start, end, key, err = ResolveRange("yesterday", "", "", now)
	if err != nil || key != "yesterday" {
		t.Fatalf("yesterday resolve failed: %v", err)
	}
	if !start.Equal(time.Date(2026, 12, 30, 0, 0, 0, 0, loc)) || !end.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, loc)) {
		t.Errorf("unexpected yesterday range: %v ~ %v", start, end)
	}

	start, end, key, err = ResolveRange("custom", "2026-12-25", "2026-12-27", now)
	if err != nil || key != "custom" {
		t.Fatalf("custom resolve failed: %v", err)
	}
	if start.Format("2006-01-02") != "2026-12-25" || end.Format("2006-01-02") != "2026-12-28" {
		t.Errorf("custom range should end exclusive next day: %v ~ %v", start, end)
	}

	if _, _, _, err := ResolveRange("custom", "", "", now); err == nil {
		t.Error("custom missing params should error")
	}
	if _, _, _, err := ResolveRange("custom", "2026-12-31", "2026-12-01", now); err == nil {
		t.Error("custom end before start should error")
	}
	if _, _, _, err := ResolveRange("custom", "2026-10-01", "2026-12-31", now); err == nil {
		t.Error("custom >31 days should error")
	}
	if _, _, _, err := ResolveRange("bogus", "", "", now); err == nil {
		t.Error("unsupported range should error")
	}
}

func TestTrackerRecordAndSnapshot(t *testing.T) {
	tr := NewTracker()
	base := time.Date(2026, 12, 31, 12, 0, 10, 0, time.Local)
	tr.now = func() time.Time { return base }

	tr.Record(RequestEvent{IP: "1.1.1.1", Bytes: 100, Time: base})
	tr.Record(RequestEvent{IP: "1.1.1.2", Bytes: 300, Blocked: true, RuleID: "sql-1", Reason: "SQL", Time: base})
	tr.Record(RequestEvent{IP: "1.1.1.3", Bytes: 50, Time: base.Add(-2 * time.Second)})

	snap := tr.Snapshot(5)
	if len(snap.Points) != 5 {
		t.Fatalf("expected 5 points, got %d", len(snap.Points))
	}
	if snap.QPS != 2 || snap.Bandwidth != 400 {
		t.Errorf("current qps/bandwidth = %v/%v, want 2/400", snap.QPS, snap.Bandwidth)
	}
	last := snap.Points[len(snap.Points)-1]
	if last.Requests != 2 || last.Blocked != 1 || last.Bytes != 400 {
		t.Errorf("unexpected last point: %+v", last)
	}
	if snap.Points[2].Requests != 1 {
		t.Errorf("expected 1 request 2s ago, got %d", snap.Points[2].Requests)
	}

	// 当前秒无请求时回退到上一秒
	tr.now = func() time.Time { return base.Add(time.Second) }
	snap2 := tr.Snapshot(5)
	if snap2.QPS != 2 || snap2.Bandwidth != 400 {
		t.Errorf("fallback to previous second failed: %v/%v", snap2.QPS, snap2.Bandwidth)
	}
}

func TestTrackerLookupGeoPrivate(t *testing.T) {
	tr := NewTracker()
	country, code, city, lat, lng := tr.LookupGeo("127.0.0.1")
	if country != "Local" || code != "Local" || city != "Local" || lat != 0 || lng != 0 {
		t.Errorf("unexpected local geo: %s %s %s %v %v", country, code, city, lat, lng)
	}
	// 未知 IP 在无 resolver 时不应 panic
	country, code, _, _, _ = tr.LookupGeo("8.8.8.8")
	if country != "" || code != "" {
		t.Errorf("expected empty geo without resolver, got %q %q", country, code)
	}
}

func TestTrackerGeoCacheBounded(t *testing.T) {
	tr := NewTracker()
	for i := 0; i < maxGeoCache+500; i++ {
		tr.geoMu.Lock()
		tr.setGeoLocked(fmt.Sprintf("198.51.%d.%d", i/250, i%250), geoEntry{country: "Test", fetched: true})
		tr.geoMu.Unlock()
	}
	tr.geoMu.Lock()
	n := len(tr.geoCache)
	tr.geoMu.Unlock()
	if n == 0 || n > maxGeoCache {
		t.Errorf("geo cache size=%d want within (0, %d]", n, maxGeoCache)
	}
}

func TestTrackerLookupGeoAsync(t *testing.T) {
	tr := NewTracker()
	tr.Configure(nil, &fakeGeoResolver{loc: &services.GeoLocation{Country: "Bulgaria", CountryCode: "BG", City: "Sofia", Latitude: 42.7, Longitude: 23.3}})
	// 首次触发异步解析
	_, _, _, _, _ = tr.LookupGeo("203.0.113.9")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c, code, city, lat, lng := tr.LookupGeo("203.0.113.9")
		if c == "Bulgaria" {
			if code != "BG" || city != "Sofia" || lat != 42.7 || lng != 23.3 {
				t.Errorf("unexpected geo fields: %s %s %v %v", code, city, lat, lng)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("async geo lookup did not populate cache")
}

type fakeGeoResolver struct{ loc *services.GeoLocation }

func (f *fakeGeoResolver) GetLocation(string) (*services.GeoLocation, error) { return f.loc, nil }

// ─── 服务聚合测试 ───

func newTestService(store *fakeStore, visits *fakeVisits, now time.Time) *Service {
	tr := NewTracker()
	tr.now = func() time.Time { return now }
	cfg := &config.Config{Sites: []config.SiteConfig{{ID: "site-1", Name: "demo-site", Domains: []string{"demo.example.com"}}}}
	var v VisitStatsProvider
	if visits != nil {
		v = visits
	}
	svc := NewServiceWithStore(store, func() *config.Config { return cfg }, v)
	svc.SetTracker(tr)
	svc.SetNow(func() time.Time { return now })
	return svc
}

func TestServiceOverview(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 31, 12, 10, 0, 0, loc)
	store := newFakeStore()

	today10 := time.Date(2026, 12, 31, 10, 0, 0, 0, loc).Unix()
	today11 := time.Date(2026, 12, 31, 11, 0, 0, 0, loc).Unix()
	yest10 := time.Date(2026, 12, 30, 10, 0, 0, 0, loc).Unix()
	store.hours[today10] = map[string]string{"total": "100", "blocked": "10", "bytes": "1000"}
	store.hours[today11] = map[string]string{"total": "50", "blocked": "5", "bytes": "500"}
	store.hours[yest10] = map[string]string{"total": "80", "blocked": "8", "bytes": "800"}
	store.ips[today10] = 7
	store.ips[today11] = 3
	store.ips[yest10] = 4

	store.attacks = []AttackRecord{
		{ID: "a1", SiteID: "site-1", IP: "1.2.3.4", Country: "China", CountryCode: "CN", City: "Jiangsu", RuleID: "xss-1", Reason: "xss", AttackType: "xss", Time: time.Date(2026, 12, 31, 10, 30, 0, 0, loc)},
		{ID: "a2", SiteID: "site-1", IP: "5.6.7.8", Country: "Russia", CountryCode: "RU", City: "Moscow", RuleID: "sql-1", Reason: "sql", AttackType: "sql", Time: time.Date(2026, 12, 31, 11, 20, 0, 0, loc)},
	}
	visits := &fakeVisits{
		stats: []map[string]interface{}{
			{"country": "China", "country_code": "CN", "city": "Jiangsu", "count": int64(5), "lat": 32.0, "lng": 118.0},
			{"country": "Bulgaria", "country_code": "BG", "city": "Sofia", "count": int64(2), "lat": 42.7, "lng": 23.3},
		},
		pv: 120, uv: 10, ip: 9, prevUV: 8, prevIP: 6,
	}
	svc := newTestService(store, visits, now)

	resp, err := svc.Overview("today", "", "")
	if err != nil {
		t.Fatalf("Overview error: %v", err)
	}
	if resp.Summary.Requests.Total != 150 || resp.Summary.Requests.PrevTotal != 80 {
		t.Errorf("unexpected request summary: %+v", resp.Summary.Requests)
	}
	if got := resp.Summary.Requests.PrevFullTotal; got != 80 {
		t.Errorf("prevFullTotal=%d want 80", got)
	}
	if resp.Summary.Requests.DeltaPercent != 87.5 {
		t.Errorf("delta=%v want 87.5", resp.Summary.Requests.DeltaPercent)
	}
	if resp.Summary.Malicious.Total != 15 || resp.Summary.Malicious.PrevTotal != 8 {
		t.Errorf("unexpected malicious summary: %+v", resp.Summary.Malicious)
	}
	if len(resp.TrafficSeries) != 13 {
		t.Fatalf("expected 13 hourly points (00..12 incl. current partial hour), got %d", len(resp.TrafficSeries))
	}
	p10 := resp.TrafficSeries[10]
	if p10.Total != 100 || p10.Filtered != 90 || p10.Blocked != 10 || p10.Bytes != 1000 || p10.IPs != 7 {
		t.Errorf("unexpected 10:00 point: %+v", p10)
	}
	if resp.Access.PV != 150 || resp.Access.UV != 10 || resp.Access.IP != 10 {
		t.Errorf("unexpected access: %+v", resp.Access)
	}
	// 同比基线使用访问日志上期 UV/IP，而非 HLL 独立 IP
	if resp.Access.UVDiff != 25 {
		t.Errorf("UVDiff=%v want 25", resp.Access.UVDiff)
	}
	if resp.Access.IPDiff != 66.67 {
		t.Errorf("IPDiff=%v want 66.67", resp.Access.IPDiff)
	}

	// 地图：请求来自访问日志，攻击来自拦截事件
	if len(resp.Map.WorldRequests) != 2 || resp.Map.WorldRequests[0].Name != "China" || resp.Map.WorldRequests[0].Value != 5 {
		t.Errorf("unexpected world requests: %+v", resp.Map.WorldRequests)
	}
	if len(resp.Map.ChinaRequests) != 1 || resp.Map.ChinaRequests[0].Name != "江苏" {
		t.Errorf("unexpected china requests: %+v", resp.Map.ChinaRequests)
	}
	if len(resp.Map.WorldAttacks) != 2 || len(resp.Map.ChinaAttacks) != 1 || resp.Map.ChinaAttacks[0].Name != "江苏" {
		t.Errorf("unexpected attack map: %+v / %+v", resp.Map.WorldAttacks, resp.Map.ChinaAttacks)
	}

	// 昨天范围
	respY, err := svc.Overview("yesterday", "", "")
	if err != nil {
		t.Fatalf("yesterday overview error: %v", err)
	}
	if respY.Summary.Requests.Total != 80 || respY.Summary.Malicious.Total != 8 {
		t.Errorf("unexpected yesterday summary: %+v", respY.Summary)
	}
	if respY.Range.Key != "yesterday" {
		t.Errorf("range key=%s", respY.Range.Key)
	}
}

func TestServiceOverviewLegacyFallbackAndEmpty(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, loc)
	store := newFakeStore()
	h := time.Date(2026, 12, 31, 7, 0, 0, 0, loc).Unix()
	store.legacyHours[h] = map[string]string{"total": "42", "blocked": "4"}
	svc := newTestService(store, nil, now)
	resp, err := svc.Overview("today", "", "")
	if err != nil {
		t.Fatalf("overview error: %v", err)
	}
	if resp.Summary.Requests.Total != 42 || resp.Summary.Malicious.Total != 4 {
		t.Errorf("legacy fallback failed: %+v / %+v", resp.Summary.Requests, resp.Summary.Malicious)
	}
	if resp.Summary.Requests.DeltaPercent != 100 {
		t.Errorf("delta with zero prev should be 100, got %v", resp.Summary.Requests.DeltaPercent)
	}
	if _, err := svc.Overview("custom", "bad", "bad"); err == nil {
		t.Error("bad custom params should error")
	}
}

func TestServiceBigScreen(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, loc)
	store := newFakeStore()
	today10 := time.Date(2026, 12, 31, 10, 0, 0, 0, loc).Unix()
	store.hours[today10] = map[string]string{"total": "200", "blocked": "3", "bytes": "5000"}
	prevDay := time.Date(2026, 12, 25, 9, 0, 0, 0, loc).Unix()
	store.hours[prevDay] = map[string]string{"total": "100", "blocked": "2", "bytes": "1000"}
	store.kv[KeyGlobalBlocked] = "300"
	store.kv[LegacyGlobalBlocked] = "291"

	store.attacks = []AttackRecord{
		{ID: "a1", SiteID: "site-1", IP: "1.2.3.4", Country: "China", CountryCode: "CN", City: "Jiangsu", RuleID: "xss-1", Reason: "xss", AttackType: "xss", Time: time.Date(2026, 12, 31, 10, 0, 0, 0, loc), Path: "/", Method: "GET"},
		{ID: "a2", SiteID: "site-1", IP: "1.2.3.4", Country: "China", CountryCode: "CN", City: "Jiangsu", RuleID: "xss-1", Reason: "xss", AttackType: "xss", Time: time.Date(2026, 12, 31, 11, 0, 0, 0, loc), Path: "/login", Method: "POST"},
		{ID: "a3", SiteID: "site-1", IP: "5.6.7.8", Country: "Russia", CountryCode: "RU", City: "Moscow", RuleID: "sql-1", Reason: "sql", AttackType: "sql", Time: time.Date(2026, 12, 31, 11, 30, 0, 0, loc)},
		{ID: "a4", SiteID: "site-1", IP: "9.9.9.9", Country: "Germany", CountryCode: "DE", City: "Berlin", RuleID: "cc", Reason: "rate", AttackType: "cc", Time: time.Date(2026, 12, 30, 11, 0, 0, 0, loc)},
		{ID: "a5", SiteID: "site-1", IP: "127.0.0.1", Country: "Local", CountryCode: "Local", City: "Local", RuleID: "xss-1", Reason: "xss", AttackType: "xss", Time: time.Date(2026, 12, 31, 11, 45, 0, 0, loc)},
	}
	svc := newTestService(store, nil, now)

	resp, err := svc.BigScreen()
	if err != nil {
		t.Fatalf("BigScreen error: %v", err)
	}
	if resp.Stats.TodayRequests != 200 || resp.Stats.TodayBlocked != 3 || resp.Stats.MaliciousRequests != 3 {
		t.Errorf("unexpected stats: %+v", resp.Stats)
	}
	if resp.Stats.TotalBlocked != 300 {
		t.Errorf("totalBlocked=%d want 300", resp.Stats.TotalBlocked)
	}
	if len(resp.Trend7d) != 7 {
		t.Fatalf("trend len=%d want 7", len(resp.Trend7d))
	}
	if resp.Trend7d[0].Date != "12-25" || resp.Trend7d[0].Blocked != 2 || resp.Trend7d[6].Blocked != 3 {
		t.Errorf("unexpected trend: %+v", resp.Trend7d)
	}
	if len(resp.BlockTypes) != 2 || resp.BlockTypes[0].Key != "xss" || resp.BlockTypes[0].Value != 3 {
		t.Errorf("unexpected block types: %+v", resp.BlockTypes)
	}
	if resp.BlockTypes[0].Percent != 75 {
		t.Errorf("xss percent=%v want 75", resp.BlockTypes[0].Percent)
	}
	if len(resp.RealtimeDefense) != 3 || resp.RealtimeDefense[0].IP != "1.2.3.4" || resp.RealtimeDefense[0].Count != 2 {
		t.Errorf("unexpected defense: %+v", resp.RealtimeDefense)
	}
	if resp.RealtimeDefense[0].Rank != 1 || resp.RealtimeDefense[1].IP != "127.0.0.1" || resp.RealtimeDefense[2].IP != "5.6.7.8" {
		t.Errorf("ranks/order unexpected: %+v", resp.RealtimeDefense)
	}
	if resp.LatestAttack == nil || resp.LatestAttack.IP != "127.0.0.1" {
		t.Fatalf("unexpected latest attack: %+v", resp.LatestAttack)
	}
	if resp.LatestAttack.Domain != "demo.example.com" || resp.LatestAttack.AttackType != "xss" {
		t.Errorf("latest attack enrich failed: %+v", resp.LatestAttack)
	}
	// 本地回环攻击只进入防护列表，不进入国家地图统计
	if len(resp.AttackMap.Countries) != 2 || len(resp.AttackMap.Arcs) != 2 {
		t.Errorf("unexpected attack map: %+v", resp.AttackMap)
	}
	for _, c := range resp.AttackMap.Countries {
		if c.Name == "Local" {
			t.Errorf("Local attack should be excluded from map: %+v", c)
		}
	}
	if resp.AttackMap.Target.Lng == 0 && resp.AttackMap.Target.Lat == 0 {
		t.Errorf("target not set: %+v", resp.AttackMap.Target)
	}
}

func TestServiceBigScreenFallbackSiteAttacks(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, loc)
	store := newFakeStore()
	store.siteAttacks["site-1"] = []AttackRecord{
		{ID: "legacy", SiteID: "site-1", IP: "8.8.4.4", Country: "United States", CountryCode: "US", RuleID: "custom", Reason: "custom", Time: time.Date(2026, 12, 31, 9, 0, 0, 0, loc)},
	}
	svc := newTestService(store, nil, now)
	resp, err := svc.BigScreen()
	if err != nil {
		t.Fatalf("BigScreen error: %v", err)
	}
	if resp.LatestAttack == nil || resp.LatestAttack.IP != "8.8.4.4" {
		t.Fatalf("fallback site attacks not used: %+v", resp.LatestAttack)
	}
	if resp.LatestAttack.AttackType != "custom" {
		t.Errorf("fallback type=%q want custom", resp.LatestAttack.AttackType)
	}
}

func TestHourFloorHalfHourTimezone(t *testing.T) {
	loc := time.FixedZone("IST", 5*3600+1800)
	start := time.Date(2026, 12, 31, 0, 0, 0, 0, loc)
	end := start.Add(2 * time.Hour)
	hours := hoursBetween(start, end)
	if len(hours) != 2 {
		t.Fatalf("expected 2 hours, got %d", len(hours))
	}
	if hours[0].Unix() != start.Unix() || hours[0].Format("15:00") != "00:00" {
		t.Errorf("first hour misaligned: %v (%s)", hours[0], hours[0].Format("15:04"))
	}
	if hours[1].Format("15:00") != "01:00" {
		t.Errorf("second hour label=%s want 01:00", hours[1].Format("15:00"))
	}
	ts := time.Date(2026, 12, 31, 0, 45, 0, 0, loc)
	if got := hourFloor(ts); !got.Equal(start) {
		t.Errorf("hourFloor=%v want %v", got, start)
	}
}

type fakeGeoWithServer struct {
	loc    *services.GeoLocation
	server *services.GeoLocation
}

func (f *fakeGeoWithServer) GetLocation(string) (*services.GeoLocation, error) { return f.loc, nil }
func (f *fakeGeoWithServer) GetServerLocation() *services.GeoLocation          { return f.server }

func TestTrackerLookupGeoPrivateIgnoresServerCountry(t *testing.T) {
	tr := NewTracker()
	tr.Configure(nil, &fakeGeoWithServer{
		loc:    &services.GeoLocation{Country: "Japan", CountryCode: "JP", City: "Tokyo"},
		server: &services.GeoLocation{Country: "Japan", CountryCode: "JP", City: "Tokyo", Latitude: 35.68, Longitude: 139.77},
	})
	country, code, city, _, _ := tr.LookupGeo("127.0.0.1")
	if country != "Local" || code != "Local" || city != "Local" {
		t.Errorf("private IP should be Local, got %s/%s/%s", country, code, city)
	}
	if loc := tr.ServerLocation(); loc == nil || loc.Country != "Japan" {
		t.Errorf("server location should still be available for target point: %+v", loc)
	}
}

func TestServiceRealtime(t *testing.T) {
	now := time.Now()
	tr := NewTracker()
	tr.now = func() time.Time { return now }
	tr.Record(RequestEvent{IP: "1.1.1.1", Bytes: 123, Time: now})
	svc := NewServiceWithStore(newFakeStore(), nil, nil)
	svc.SetTracker(tr)
	m := svc.Realtime()
	if m["qps"] != float64(1) || m["bandwidth"] != float64(123) {
		t.Errorf("unexpected realtime snapshot: %+v", m)
	}
}
