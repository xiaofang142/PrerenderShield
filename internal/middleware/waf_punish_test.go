package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"prerender-shield/internal/config"
	"prerender-shield/internal/firewall/punish"
	pkgredis "prerender-shield/internal/redis"
)

func withMemoryPunishStore(t *testing.T) *punish.MemoryStore {
	t.Helper()
	store := punish.NewMemoryStore()
	oldFactory := newPunishStore
	newPunishStore = func(*pkgredis.Client) punish.Store { return store }
	t.Cleanup(func() {
		newPunishStore = oldFactory
		wafLogObserver = nil
	})
	return store
}

func punishSite(p config.PunishmentConfig) config.SiteConfig {
	return config.SiteConfig{
		ID: "site-punish",
		Firewall: config.FirewallConfig{
			Enabled:    true,
			Blacklist:  []string{"192.168.1.100"},
			Punishment: p,
			ActionConfig: config.ActionConfig{
				BlockMessage: "Access denied",
			},
		},
	}
}

func TestWafMiddleware_Punish_AutoBanAfterThreshold(t *testing.T) {
	store := withMemoryPunishStore(t)
	router, logs := newWafActionTestRouter(punishSite(config.PunishmentConfig{
		Enabled: true, Threshold: 2, WindowSec: 60, BanSeconds: 60,
	}))

	// 第 1 次命中：黑名单拦截并累计 1 次
	w1 := doWafRequest(router, "/a")
	assert.Equal(t, http.StatusForbidden, w1.Code)
	require.Len(t, *logs, 1)
	assert.Equal(t, "ip_blacklist", (*logs)[0].RuleID)

	// 第 2 次命中：达到阈值，写入限时封禁
	w2 := doWafRequest(router, "/b")
	assert.Equal(t, http.StatusForbidden, w2.Code)
	require.Len(t, *logs, 2)
	assert.Equal(t, "ip_blacklist", (*logs)[1].RuleID)
	rec, ok := store.Get("site-punish", "192.168.1.100", time.Now())
	require.True(t, ok, "second hit must trigger punishment")
	assert.False(t, rec.Permanent)
	assert.Greater(t, rec.ExpiresAt, time.Now().Unix())

	// 第 3 次：命中处罚记录，规则标记 ip_punish
	w3 := doWafRequest(router, "/c")
	assert.Equal(t, http.StatusForbidden, w3.Code)
	assert.Contains(t, w3.Body.String(), "IP is temporarily blocked by WAF punishment policy")
	require.Len(t, *logs, 3)
	assert.Equal(t, "ip_punish", (*logs)[2].RuleID)
	assert.Contains(t, (*logs)[2].Reason, "IP is banned")
}

func TestWafMiddleware_Punish_PermanentPolicy(t *testing.T) {
	store := withMemoryPunishStore(t)
	router, _ := newWafActionTestRouter(punishSite(config.PunishmentConfig{
		Enabled: true, Threshold: 1, Permanent: true,
	}))

	_ = doWafRequest(router, "/a")
	rec, ok := store.Get("site-punish", "192.168.1.100", time.Now().Add(24*365*time.Hour))
	require.True(t, ok, "permanent punishment not stored")
	assert.True(t, rec.Permanent)
	assert.Equal(t, int64(0), rec.ExpiresAt)
}

func TestWafMiddleware_Punish_ObserveModeNoStrike(t *testing.T) {
	store := withMemoryPunishStore(t)
	site := punishSite(config.PunishmentConfig{Enabled: true, Threshold: 1, BanSeconds: 60})
	site.Firewall.ActionConfig.ObserveMode = true
	router, _ := newWafActionTestRouter(site)

	for i := 0; i < 3; i++ {
		w := doWafRequest(router, "/obs")
		assert.Equal(t, http.StatusOK, w.Code)
	}
	if _, ok := store.Get("site-punish", "192.168.1.100", time.Now()); ok {
		t.Fatal("observe mode must not auto-punish")
	}
}

func TestWafMiddleware_Punish_ExpiredAutoUnban(t *testing.T) {
	store := withMemoryPunishStore(t)
	site := punishSite(config.PunishmentConfig{Enabled: true, Threshold: 100, BanSeconds: 60})
	// 预置一条已过期的限时处罚
	require.NoError(t, store.Ban("site-punish", punish.Record{
		IP: "192.168.1.100", ExpiresAt: time.Now().Add(-time.Minute).Unix(), Reason: "old",
	}))
	router, logs := newWafActionTestRouter(site)

	w := doWafRequest(router, "/expired")
	assert.Equal(t, http.StatusForbidden, w.Code) // 仍被黑名单拦截
	require.Len(t, *logs, 1)
	assert.Equal(t, "ip_blacklist", (*logs)[0].RuleID, "expired punishment must be auto-lifted")
}

func TestWafMiddleware_Punish_DisabledDoesNotStrike(t *testing.T) {
	store := withMemoryPunishStore(t)
	router, logs := newWafActionTestRouter(punishSite(config.PunishmentConfig{Enabled: false, Threshold: 1}))

	for i := 0; i < 2; i++ {
		_ = doWafRequest(router, "/off")
	}
	require.Len(t, *logs, 2)
	for _, l := range *logs {
		assert.Equal(t, "ip_blacklist", l.RuleID)
	}
	if _, ok := store.Get("site-punish", "192.168.1.100", time.Now()); ok {
		t.Fatal("disabled policy must not punish")
	}
}

// 白名单 IP 不受处罚影响
func TestWafMiddleware_Punish_WhitelistBypass(t *testing.T) {
	store := withMemoryPunishStore(t)
	site := punishSite(config.PunishmentConfig{Enabled: true, Threshold: 1})
	site.Firewall.Whitelist = []string{"192.168.1.100"}
	router, _ := newWafActionTestRouter(site)
	_ = store.Ban("site-punish", punish.Record{IP: "192.168.1.100", Permanent: true})

	req := httptest.NewRequest(http.MethodGet, "/wl", nil)
	req.Header.Set("X-Forwarded-For", "192.168.1.100")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}
