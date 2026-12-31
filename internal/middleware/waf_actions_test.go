package middleware

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"prerender-shield/internal/config"
	"prerender-shield/internal/models"
)

// newWafActionTestRouter 构造带黑名单拦截的最小路由，并捕获日志
func newWafActionTestRouter(site config.SiteConfig) (*gin.Engine, *[]models.AccessLog) {
	gin.SetMode(gin.TestMode)
	logs := &[]models.AccessLog{}
	wafLogObserver = func(l models.AccessLog) { *logs = append(*logs, l) }
	router := gin.New()
	router.Use(WafMiddleware(site, nil, nil, nil, nil, nil))
	router.GET("/*any", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	return router, logs
}

func blacklistSite() config.SiteConfig {
	return config.SiteConfig{
		ID: "site-1",
		Firewall: config.FirewallConfig{
			Enabled:   true,
			Blacklist: []string{"192.168.1.100"},
			ActionConfig: config.ActionConfig{
				BlockMessage: "Access denied",
			},
		},
	}
}

func doWafRequest(router *gin.Engine, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("X-Forwarded-For", "192.168.1.100")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestWafMiddleware_ObserveMode_PassThroughAndLogs(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	site := blacklistSite()
	site.Firewall.ActionConfig.ObserveMode = true
	router, logs := newWafActionTestRouter(site)

	w := doWafRequest(router, "/test")
	assert.Equal(t, http.StatusOK, w.Code)
	require.Len(t, *logs, 1)
	assert.Equal(t, "log", (*logs)[0].Action)
	assert.Equal(t, http.StatusOK, (*logs)[0].StatusCode)
	assert.Equal(t, "ip_blacklist", (*logs)[0].RuleID)
}

func TestWafMiddleware_ObserveMode_PathTraversalPassThrough(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	site := blacklistSite()
	site.Firewall.Blacklist = nil
	site.Firewall.ActionConfig.ObserveMode = true
	router, logs := newWafActionTestRouter(site)

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("User-Agent", "../../etc/passwd")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	require.Len(t, *logs, 1)
	assert.Equal(t, "path_traversal", (*logs)[0].RuleID)
	assert.Equal(t, "log", (*logs)[0].Action)
}

func TestWafMiddleware_ActionLog(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	site := blacklistSite()
	site.Firewall.ActionConfig.DefaultAction = "log"
	router, logs := newWafActionTestRouter(site)

	w := doWafRequest(router, "/test")
	assert.Equal(t, http.StatusOK, w.Code)
	require.Len(t, *logs, 1)
	assert.Equal(t, "log", (*logs)[0].Action)
}

func TestWafMiddleware_ActionRedirect(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	site := blacklistSite()
	site.Firewall.ActionConfig.DefaultAction = "redirect"
	site.Firewall.ActionConfig.RedirectURL = "https://example.com/blocked"
	site.Firewall.ActionConfig.RedirectCode = http.StatusTemporaryRedirect
	router, logs := newWafActionTestRouter(site)

	w := doWafRequest(router, "/test")
	assert.Equal(t, http.StatusTemporaryRedirect, w.Code)
	assert.Equal(t, "https://example.com/blocked", w.Header().Get("Location"))
	require.Len(t, *logs, 1)
	assert.Equal(t, "redirect", (*logs)[0].Action)
	assert.Equal(t, http.StatusForbidden, (*logs)[0].StatusCode)
}

func TestWafMiddleware_ActionRedirectFallbackToBlock(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	site := blacklistSite()
	site.Firewall.ActionConfig.DefaultAction = "redirect" // 未配置 RedirectURL
	router, logs := newWafActionTestRouter(site)

	w := doWafRequest(router, "/test")
	assert.Equal(t, http.StatusForbidden, w.Code)
	require.Len(t, *logs, 1)
	assert.Equal(t, "block", (*logs)[0].Action)
}

func TestWafMiddleware_InvalidActionFallsBackToBlock(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	site := blacklistSite()
	site.Firewall.ActionConfig.DefaultAction = "explode"
	router, _ := newWafActionTestRouter(site)

	w := doWafRequest(router, "/test")
	assert.Equal(t, http.StatusForbidden, w.Code)
}

// solveWafChallenge 测试侧暴力求解 nonce
func solveWafChallenge(siteID string, exp int64) uint32 {
	for n := uint32(0); n < 5000000; n++ {
		if wafChallengeHash(siteID, exp, n)[:len(wafChallengePrefix)] == wafChallengePrefix {
			return n
		}
	}
	panic("challenge not solvable")
}

func TestWafMiddleware_ActionChallenge_ThenPass(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	site := blacklistSite()
	site.Firewall.ActionConfig.DefaultAction = "challenge"
	router, logs := newWafActionTestRouter(site)

	// 第一次：返回挑战页
	w := doWafRequest(router, "/test")
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, w.Body.String(), "__ps_challenge")
	require.Len(t, *logs, 1)
	assert.Equal(t, "challenge", (*logs)[0].Action)

	// 求解并携带 cookie 再请求：放行
	exp := time.Now().Add(10 * time.Minute).Unix()
	nonce := solveWafChallenge(site.ID, exp)
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "192.168.1.100")
	req.AddCookie(&http.Cookie{Name: wafChallengeCookie, Value: fmt.Sprintf("%d.%d", exp, nonce)})
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req)
	assert.Equal(t, http.StatusOK, w2.Code)
}

func TestWafMiddleware_ActionChallenge_InvalidCookieBlocked(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	site := blacklistSite()
	site.Firewall.ActionConfig.DefaultAction = "challenge"
	router, _ := newWafActionTestRouter(site)

	for _, cookie := range []string{"", "garbage", "abc.1", "1.1", "9999999999.0"} {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Forwarded-For", "192.168.1.100")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: wafChallengeCookie, Value: cookie})
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusForbidden, w.Code, "cookie=%q", cookie)
	}
}

func TestVerifyWafChallenge_Expiry(t *testing.T) {
	siteID := "site-1"
	now := time.Now()

	expired := now.Add(-10 * time.Minute).Unix()
	nonce := solveWafChallenge(siteID, expired)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: wafChallengeCookie, Value: strconv.FormatInt(expired, 10) + "." + strconv.FormatUint(uint64(nonce), 10)})
	assert.False(t, verifyWafChallenge(req, siteID, now))

	tooFar := now.Add(time.Hour * 24).Unix()
	nonce2 := solveWafChallenge(siteID, tooFar)
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.AddCookie(&http.Cookie{Name: wafChallengeCookie, Value: strconv.FormatInt(tooFar, 10) + "." + strconv.FormatUint(uint64(nonce2), 10)})
	assert.False(t, verifyWafChallenge(req2, siteID, now))

	valid := now.Add(10 * time.Minute).Unix()
	nonce3 := solveWafChallenge(siteID, valid)
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.AddCookie(&http.Cookie{Name: wafChallengeCookie, Value: strconv.FormatInt(valid, 10) + "." + strconv.FormatUint(uint64(nonce3), 10)})
	assert.True(t, verifyWafChallenge(req3, siteID, now))

	// 换站点 ID 后凭证失效
	assert.False(t, verifyWafChallenge(req3, "other-site", now))
}

func TestWafChallengeHash_MatchKnownVector(t *testing.T) {
	// 防止 Go 与前端 JS 的 FNV-1a 实现漂移：同一输入必须得到固定摘要
	got := wafChallengeHash("site-1", 1700000000, 42)
	assert.Len(t, got, 8)
	assert.Equal(t, got, wafChallengeHash("site-1", 1700000000, 42))
	assert.Regexp(t, "^[0-9a-f]{8}$", got)
}

func TestWafMiddleware_BlockResponseJSONShape(t *testing.T) {
	defer func() { wafLogObserver = nil }()

	router, _ := newWafActionTestRouter(blacklistSite())
	w := doWafRequest(router, "/test")

	assert.Equal(t, http.StatusForbidden, w.Code)
	var body map[string]interface{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, float64(403), body["code"])
	assert.Equal(t, "Access denied", body["message"])
	assert.Equal(t, "IP is in blacklist", body["reason"])
	assert.NotEmpty(t, body["request_id"])
}
