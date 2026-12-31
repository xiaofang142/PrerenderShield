package punish

import (
	"testing"
	"time"
)

func TestPolicyNormalize(t *testing.T) {
	p := Policy{Enabled: true}.Normalize()
	if p.Threshold != 5 || p.Window != 60*time.Second || p.Ban != 600*time.Second || p.Permanent {
		t.Fatalf("unexpected defaults: %+v", p)
	}
	perm := Policy{Enabled: true, Permanent: true}.Normalize()
	if !perm.Permanent || perm.Ban != 0 {
		t.Fatalf("permanent policy normalized wrongly: %+v", perm)
	}
}

func TestService_ManualBanTempAndPermanent(t *testing.T) {
	st := NewMemoryStore()
	svc := NewService(st)
	now := time.Unix(1_700_000_000, 0)

	if err := svc.Ban("s1", "1.2.3.4", false, 60, "manual", now); err != nil {
		t.Fatal(err)
	}
	rec, ok := svc.Get("s1", "1.2.3.4", now.Add(30*time.Second))
	if !ok || rec.Permanent || rec.RemainingSeconds(now.Add(30*time.Second)) != 30 {
		t.Fatalf("temp ban wrong: ok=%v rec=%+v", ok, rec)
	}
	// 到期自动解封
	if _, ok := svc.Get("s1", "1.2.3.4", now.Add(61*time.Second)); ok {
		t.Fatal("expired temp ban must auto-expire")
	}

	if err := svc.Ban("s1", "5.6.7.8", true, 0, "permanent", now); err != nil {
		t.Fatal(err)
	}
	rec2, ok := svc.Get("s1", "5.6.7.8", now.Add(100000*time.Hour))
	if !ok || !rec2.Permanent || rec2.RemainingSeconds(now) != -1 {
		t.Fatalf("permanent ban wrong: ok=%v rec=%+v", ok, rec2)
	}
	if err := svc.Ban("s1", "", false, 60, "", now); err == nil {
		t.Fatal("empty ip must fail")
	}
	if err := svc.Ban("s1", "9.9.9.9", false, 0, "", now); err == nil {
		t.Fatal("temp ban without seconds must fail")
	}
}

func TestService_OnHitThresholdAndUnban(t *testing.T) {
	st := NewMemoryStore()
	svc := NewService(st)
	now := time.Unix(1_700_000_000, 0)
	p := Policy{Enabled: true, Threshold: 3, Window: time.Minute, Ban: 30 * time.Second}

	// 前两次不触发
	for i := 0; i < 2; i++ {
		if trig, _ := svc.OnHit("s1", "10.0.0.1", p, "sql injection", now); trig {
			t.Fatalf("hit %d should not trigger", i+1)
		}
	}
	trig, rec := svc.OnHit("s1", "10.0.0.1", p, "sql injection", now)
	if !trig || rec == nil || rec.Strikes != 3 || rec.Permanent {
		t.Fatalf("3rd hit must trigger temp ban: trig=%v rec=%+v", trig, rec)
	}
	if got, ok := svc.Get("s1", "10.0.0.1", now.Add(10*time.Second)); !ok || got.Reason != "sql injection" {
		t.Fatalf("ban not visible: ok=%v rec=%+v", ok, got)
	}
	// 已在处罚中不重复触发
	if trig2, _ := svc.OnHit("s1", "10.0.0.1", p, "x", now); trig2 {
		t.Fatal("already banned must not retrigger")
	}

	// 解封后计数清零，可重新累计
	if err := svc.Unban("s1", "10.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.Get("s1", "10.0.0.1", now); ok {
		t.Fatal("unban failed")
	}
	for i := 0; i < 2; i++ {
		if trig, _ := svc.OnHit("s1", "10.0.0.1", p, "x", now); trig {
			t.Fatal("strikes must be cleared after unban")
		}
	}
}

func TestService_OnHitPermanentAndDisabled(t *testing.T) {
	svc := NewService(NewMemoryStore())
	now := time.Unix(1_700_000_000, 0)

	// 策略关闭：永不触发
	pOff := Policy{Enabled: false, Threshold: 1}
	if trig, _ := svc.OnHit("s1", "2.2.2.2", pOff, "x", now); trig {
		t.Fatal("disabled policy must not punish")
	}

	// 永久策略
	pPerm := Policy{Enabled: true, Threshold: 1, Permanent: true}
	trig, rec := svc.OnHit("s1", "3.3.3.3", pPerm, "xss", now)
	if !trig || rec == nil || !rec.Permanent {
		t.Fatalf("permanent punishment not applied: %+v", rec)
	}
}

func TestList_FiltersExpiredAndSorts(t *testing.T) {
	st := NewMemoryStore()
	now := time.Unix(1_700_000_000, 0)
	_ = st.Ban("s1", Record{IP: "1.1.1.1", ExpiresAt: now.Add(-time.Minute).Unix(), CreatedAt: now.Unix() - 100})
	_ = st.Ban("s1", Record{IP: "2.2.2.2", Permanent: true, CreatedAt: now.Unix() - 50})
	_ = st.Ban("s1", Record{IP: "3.3.3.3", ExpiresAt: now.Add(time.Minute).Unix(), CreatedAt: now.Unix()})
	list := st.List("s1", now)
	if len(list) != 2 {
		t.Fatalf("expected 2 active records, got %d: %+v", len(list), list)
	}
	if list[0].IP != "3.3.3.3" || list[1].IP != "2.2.2.2" {
		t.Fatalf("unexpected sort: %+v", list)
	}
}
