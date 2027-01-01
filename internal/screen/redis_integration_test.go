package screen

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
)

// newIntegrationRedis 连接本地 Redis 的隔离 DB；不可用时跳过集成用例。
func newIntegrationRedis(t *testing.T) *redis.Client {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: "localhost:6379", DB: 14})
	if err := client.Ping(context.Background()).Err(); err != nil {
		_ = client.Close()
		t.Skipf("redis unavailable, skip integration test: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestTrackerFlushRedis_AttackOrderAndAggregates(t *testing.T) {
	client := newIntegrationRedis(t)
	ctx := context.Background()

	base := time.Date(2032, 3, 1, 10, 0, 0, 0, time.Local)
	hourKey := KeyHourlyPrefix + itoa(hourFloor(base).Unix())
	ipsKey := KeyIPsPrefix + itoa(hourFloor(base).Unix())
	cleanup := func() {
		client.Del(ctx, hourKey, ipsKey, KeyAttacks, KeyGlobalTotal, KeyGlobalBlocked)
	}
	cleanup()
	t.Cleanup(cleanup)

	tr := NewTracker()
	tr.raw = client
	events := []RequestEvent{
		{SiteID: "s1", IP: "1.1.1.1", Method: "GET", Path: "/old", RuleID: "sql-1", Reason: "SQL", Blocked: true, Bytes: 10, Time: base},
		{SiteID: "s1", IP: "2.2.2.2", Method: "POST", Path: "/new", RuleID: "xss-1", Reason: "XSS", Blocked: true, Bytes: 20, Time: base.Add(time.Second)},
	}
	tr.flushRedis(events)

	// 最新事件必须位于列表头部
	list, err := client.LRange(ctx, KeyAttacks, 0, 1).Result()
	if err != nil || len(list) != 2 {
		t.Fatalf("unexpected attack list: %v len=%d", err, len(list))
	}
	if !strings.Contains(list[0], "2.2.2.2") || strings.Contains(list[0], "1.1.1.1") {
		t.Errorf("head should be newest event 2.2.2.2, got %s", list[0])
	}
	if !strings.Contains(list[1], "1.1.1.1") {
		t.Errorf("second should be older event 1.1.1.1, got %s", list[1])
	}

	h, err := client.HGetAll(ctx, hourKey).Result()
	if err != nil {
		t.Fatalf("hgetall: %v", err)
	}
	if h["total"] != "2" || h["blocked"] != "2" || h["bytes"] != "30" {
		t.Errorf("unexpected hourly aggregates: %+v", h)
	}
	if n, _ := client.PFCount(ctx, ipsKey).Result(); n != 2 {
		t.Errorf("unique ips=%d want 2", n)
	}
	if v, _ := client.Get(ctx, KeyGlobalTotal).Int64(); v != 2 {
		t.Errorf("global total=%d want 2", v)
	}
	if v, _ := client.Get(ctx, KeyGlobalBlocked).Int64(); v != 2 {
		t.Errorf("global blocked=%d want 2", v)
	}
}

func TestRedisStore_readHoursBatchAndLegacyFallback(t *testing.T) {
	client := newIntegrationRedis(t)
	ctx := context.Background()

	h1 := time.Date(2032, 4, 1, 8, 0, 0, 0, time.Local)
	h2 := time.Date(2032, 4, 1, 9, 0, 0, 0, time.Local)
	h3 := time.Date(2032, 4, 1, 10, 0, 0, 0, time.Local)
	keys := []string{
		KeyHourlyPrefix + itoa(h1.Unix()), KeyIPsPrefix + itoa(h1.Unix()),
		LegacyHourlyPrefix + itoa(h2.Unix()),
		KeyHourlyPrefix + itoa(h3.Unix()), KeyIPsPrefix + itoa(h3.Unix()),
	}
	cleanup := func() { client.Del(ctx, keys...) }
	cleanup()
	t.Cleanup(cleanup)

	client.HSet(ctx, KeyHourlyPrefix+itoa(h1.Unix()), "total", 100, "blocked", 10, "bytes", 500)
	client.PFAdd(ctx, KeyIPsPrefix+itoa(h1.Unix()), "1.1.1.1", "2.2.2.2")
	client.HSet(ctx, LegacyHourlyPrefix+itoa(h2.Unix()), "total", 42, "blocked", 4)

	store := NewRedisStore(client)
	res, err := store.readHoursBatch(ctx, []time.Time{h1, h2, h3})
	if err != nil {
		t.Fatalf("readHoursBatch error: %v", err)
	}
	if len(res) != 3 {
		t.Fatalf("expected 3 hours, got %d", len(res))
	}
	s1 := res[h1.Unix()]
	if s1.total != 100 || s1.blocked != 10 || s1.bytes != 500 || s1.ips != 2 {
		t.Errorf("unexpected h1 stat: %+v", s1)
	}
	s2 := res[h2.Unix()]
	if s2.total != 42 || s2.blocked != 4 || s2.ips != 0 {
		t.Errorf("unexpected legacy fallback stat: %+v", s2)
	}
	s3 := res[h3.Unix()]
	if s3.total != 0 || s3.blocked != 0 || s3.bytes != 0 || s3.ips != 0 {
		t.Errorf("unexpected empty hour stat: %+v", s3)
	}

	// 验证 Service.readHours 走 pipeline 批量分支且保持时间顺序
	svc := NewServiceWithStore(store, nil, nil)
	stats := svc.readHours(ctx, h1, h3.Add(time.Hour))
	if len(stats) != 3 {
		t.Fatalf("readHours len=%d want 3", len(stats))
	}
	if stats[0].time.Format("15:00") != "08:00" || stats[0].total != 100 {
		t.Errorf("unexpected stats[0]: %+v", stats[0])
	}
	if stats[1].total != 42 || stats[2].total != 0 {
		t.Errorf("unexpected stats[1]/[2]: %+v / %+v", stats[1], stats[2])
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
