package auth

import (
	"testing"
	"time"

	"prerender-shield/internal/redis"
)

func newTestLoginProtection(t *testing.T) *LoginProtection {
	t.Helper()
	client, err := redis.NewClient("localhost:6379", "", 0)
	if err != nil {
		t.Skipf("redis unavailable: %v", err)
	}
	return NewLoginProtection(client)
}

func cleanupLoginKeys(t *testing.T, p *LoginProtection, ip, user string) {
	t.Helper()
	for _, k := range []string{
		"bf:login:combo:" + ip + ":" + user, "bf:login:combo:" + ip + ":" + user + ":ban",
		"bf:login:ip:" + ip + ":ban",
		"bf:2fa:uid:" + user, "bf:2fa:uid:" + user + ":lock",
		"bf:2fa:ip:" + ip + ":ban",
	} {
		_ = p.redisClient.Del(k)
	}
}

func TestLoginProtection_BanAfterThreshold(t *testing.T) {
	p := newTestLoginProtection(t)
	const ip = "10.9.0.1"
	const user = "bfuser1"
	cleanupLoginKeys(t, p, ip, user)
	defer cleanupLoginKeys(t, p, ip, user)

	if banned, _ := p.BeforeLogin(ip, user); banned {
		t.Fatal("clean state must not be banned")
	}
	// 阈值 8 次 → 第 8 次触发组合封禁
	for i := 0; i < 7; i++ {
		if d := p.RecordLoginFailure(ip, user); d > 25*time.Second {
			t.Fatalf("delay %v exceeds cap", d)
		}
		if banned, _ := p.BeforeLogin(ip, user); banned {
			t.Fatalf("banned early at attempt %d", i+1)
		}
	}
	p.RecordLoginFailure(ip, user)
	banned, retry := p.BeforeLogin(ip, user)
	if !banned {
		t.Fatal("expected ban after threshold failures")
	}
	if retry <= 0 || retry > int64(comboBan.Seconds()) {
		t.Fatalf("retry-after %d out of range", retry)
	}
}

func TestLoginProtection_SuccessClearsCombo(t *testing.T) {
	p := newTestLoginProtection(t)
	const ip = "10.9.0.2"
	const user = "bfuser2"
	cleanupLoginKeys(t, p, ip, user)
	defer cleanupLoginKeys(t, p, ip, user)

	for i := 0; i < 5; i++ {
		p.RecordLoginFailure(ip, user)
	}
	p.RecordLoginSuccess(ip, user)
	if banned, _ := p.BeforeLogin(ip, user); banned {
		t.Fatal("success must clear combo ban")
	}
	// IP 维度未触发：再失败从 0 重新计数
	if d := p.RecordLoginFailure(ip, user); d > 2*time.Second {
		t.Fatalf("combo counter not reset, delay=%v", d)
	}
}

func TestLoginProtection_ProgressiveDelay(t *testing.T) {
	p := newTestLoginProtection(t)
	const ip = "10.9.0.3"
	const user = "bfuser3"
	cleanupLoginKeys(t, p, ip, user)
	defer cleanupLoginKeys(t, p, ip, user)

	first := p.RecordLoginFailure(ip, user)
	if first != time.Second {
		t.Fatalf("first delay = %v, want 1s", first)
	}
	// 指数：1,2,4,8,16,25(cap)…
	caps := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 25 * time.Second}
	for i, want := range caps {
		got := p.RecordLoginFailure(ip, user)
		if got != want {
			t.Fatalf("attempt %d delay = %v, want %v", i+2, got, want)
		}
	}
}

func TestLoginProtection_IPKeySeparateUsers(t *testing.T) {
	p := newTestLoginProtection(t)
	const ip = "10.9.0.4"
	cleanupLoginKeys(t, p, ip, "bfuser4a")
	cleanupLoginKeys(t, p, ip, "bfuser4b")
	defer func() {
		cleanupLoginKeys(t, p, ip, "bfuser4a")
		cleanupLoginKeys(t, p, ip, "bfuser4b")
	}()

	// 同 IP 打两个账号（密码喷洒）：组合键互不影响
	for i := 0; i < 6; i++ {
		p.RecordLoginFailure(ip, "bfuser4a")
	}
	if banned, _ := p.BeforeLogin(ip, "bfuser4b"); banned {
		t.Fatal("other user on same IP must not be combo-banned")
	}
}

func TestLoginProtection_NilClientNoOp(t *testing.T) {
	p := NewLoginProtection(nil)
	if banned, _ := p.BeforeLogin("1.2.3.4", "u"); banned {
		t.Fatal("nil client must never ban")
	}
	if d := p.RecordLoginFailure("1.2.3.4", "u"); d != 0 {
		t.Fatal("nil client must return zero delay")
	}
}

func TestLoginProtection_2FALock(t *testing.T) {
	p := newTestLoginProtection(t)
	const uid = "bfuid5"
	const ip = "10.9.0.5"
	cleanupLoginKeys(t, p, ip, uid)
	defer cleanupLoginKeys(t, p, ip, uid)

	if banned, _ := p.Before2FA(uid, ip); banned {
		t.Fatal("clean 2FA state must not be banned")
	}
	for i := 0; i < 9; i++ {
		p.Record2FAFailure(uid, ip)
		if banned, _ := p.Before2FA(uid, ip); banned {
			t.Fatalf("2FA locked early at attempt %d", i+1)
		}
	}
	p.Record2FAFailure(uid, ip)
	if banned, retry := p.Before2FA(uid, ip); !banned || retry <= 0 {
		t.Fatal("expected 2FA lock after threshold")
	}
	p.Record2FASuccess(uid, ip)
	if banned, _ := p.Before2FA(uid, ip); banned {
		t.Fatal("success must clear 2FA lock")
	}
}

func TestLoginProtection_SanitizeKeyPart(t *testing.T) {
	if got := sanitizeKeyPart("user:with:colons"); got != "userwithcolons" {
		t.Fatalf("colon injection not stripped: %q", got)
	}
	long := make([]byte, 200)
	for i := range long {
		long[i] = 'a'
	}
	if got := sanitizeKeyPart(string(long)); len(got) != 64 {
		t.Fatalf("long key not truncated: %d", len(got))
	}
}
