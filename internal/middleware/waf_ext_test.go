package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"prerender-shield/internal/config"
	"prerender-shield/internal/models"
	"prerender-shield/internal/repository"
	"prerender-shield/internal/wafconf"
)

func TestEvalAdvancedRateLimit(t *testing.T) {
	ext := &wafconf.ExtConfig{
		RateLimits: []wafconf.AdvancedRateRule{{
			Name: "api-limit", Paths: []string{`^/api/`}, Requests: 2, WindowSec: 60,
		}},
	}
	counts := map[string]int64{}
	incr := func(key string, w time.Duration) int64 { counts[key]++; return counts[key] }
	req := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	for i := 1; i <= 3; i++ {
		blocked, rule := evalAdvancedRateLimit(req, "s1", ext, "1.2.3.4", incr)
		if i <= 2 {
			assert.False(t, blocked, "request %d should pass", i)
		} else {
			assert.True(t, blocked)
			assert.Equal(t, "api-limit", rule)
		}
	}
	// 不匹配路径不计数
	reqOther := httptest.NewRequest(http.MethodGet, "/static/a.js", nil)
	blocked, _ := evalAdvancedRateLimit(reqOther, "s1", ext, "1.2.3.4", incr)
	assert.False(t, blocked)
}

func TestEvalAdvancedRateLimit_SessionAndWhitelist(t *testing.T) {
	ext := &wafconf.ExtConfig{
		IPGroups: map[string][]string{"office": {"10.0.0.0/8"}},
		RateLimits: []wafconf.AdvancedRateRule{{
			Name: "login-session", Paths: []string{`^/login$`}, Requests: 1, WindowSec: 60,
			SessionFrom: "cookie", SessionKey: "sid", WhitelistIPGroups: []string{"office"},
		}},
	}
	counts := map[string]int64{}
	incr := func(key string, w time.Duration) int64 { counts[key]++; return counts[key] }
	mk := func(ip, sid string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/login", nil)
		r.AddCookie(&http.Cookie{Name: "sid", Value: sid})
		return r
	}
	// 白名单组绕过
	if blocked, _ := evalAdvancedRateLimit(mk("10.1.1.1", "a"), "s1", ext, "10.1.1.1", incr); blocked {
		t.Fatal("whitelisted group should bypass")
	}
	// 同一 session 第 2 次拦截，不同 session 独立
	if blocked, _ := evalAdvancedRateLimit(mk("2.2.2.2", "a"), "s1", ext, "2.2.2.2", incr); blocked {
		t.Fatal("first session hit should pass")
	}
	if blocked, _ := evalAdvancedRateLimit(mk("2.2.2.2", "a"), "s1", ext, "2.2.2.2", incr); !blocked {
		t.Fatal("second same-session hit must block")
	}
	if blocked, _ := evalAdvancedRateLimit(mk("2.2.2.2", "b"), "s1", ext, "2.2.2.2", incr); blocked {
		t.Fatal("different session should not be blocked")
	}
}

func TestReplayGuard(t *testing.T) {
	secret := "s3cr3t"
	cfg := &wafconf.ReplayConfig{Enabled: true, Secret: secret, ToleranceSec: 300}
	now := time.Unix(1_800_000_000, 0)
	sign := func(ts, nonce string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(ts + "\n" + nonce + "\n" + http.MethodPost + "\n" + "/pay"))
		return hex.EncodeToString(mac.Sum(nil))
	}
	mk := func(ts, nonce, sig string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/pay", nil)
		r.Header.Set("X-Timestamp", ts)
		r.Header.Set("X-Nonce", nonce)
		r.Header.Set("X-Signature", sig)
		return r
	}
	ts := strconv.FormatInt(now.Unix(), 10)
	// 正常通过
	if msg := checkReplayGuard(mk(ts, "n1", sign(ts, "n1")), cfg, "s1", now); msg != "" {
		t.Fatalf("valid request rejected: %s", msg)
	}
	// 重放拒绝
	if msg := checkReplayGuard(mk(ts, "n1", sign(ts, "n1")), cfg, "s1", now); !strings.Contains(msg, "replay") {
		t.Fatalf("replay not rejected: %q", msg)
	}
	// 错签名
	if msg := checkReplayGuard(mk(ts, "n2", "deadbeef"), cfg, "s1", now); !strings.Contains(msg, "signature") {
		t.Fatalf("bad signature accepted: %q", msg)
	}
	// 过期时间戳
	old := strconv.FormatInt(now.Add(-time.Hour).Unix(), 10)
	if msg := checkReplayGuard(mk(old, "n3", sign(old, "n3")), cfg, "s1", now); !strings.Contains(msg, "tolerance") {
		t.Fatalf("stale timestamp accepted: %q", msg)
	}
	// 缺头
	if msg := checkReplayGuard(httptest.NewRequest(http.MethodPost, "/pay", nil), cfg, "s1", now); !strings.Contains(msg, "missing") {
		t.Fatalf("missing headers accepted: %q", msg)
	}
}

func TestWaitRoomMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := repository.NewWafRepositoryInMemory()
	_ = repo.UpdateWafConfig(&models.WafConfig{
		SiteID: "site-wr", Enabled: true,
		Ext: &wafconf.ExtConfig{WaitRoom: &wafconf.WaitRoomConfig{Enabled: true, MaxConcurrent: 1, LeaseSec: 5, RetryAfterSec: 2}},
	})
	site := config.SiteConfig{ID: "site-wr"}
	r := gin.New()
	r.Use(WaitRoomMiddleware(site, repo))
	entered := make(chan struct{})
	release := make(chan struct{})
	r.GET("/slow", func(c *gin.Context) {
		close(entered)
		<-release
		c.String(http.StatusOK, "ok")
	})
	done := make(chan int)
	go func() {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/slow", nil))
		done <- w.Code
	}()
	<-entered
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/slow", nil))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "2", w.Header().Get("Retry-After"))
	close(release)
	<-done
}

func TestErrorLimitAndBlockPage(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cfg := &wafconf.ErrorRateConfig{Enabled: true, Threshold: 2, WindowSec: 60, BanSec: 60}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if errorLimitHit(req, "s-el", "9.9.9.9", 500, cfg, nil, nil, now) {
		t.Fatal("should not ban at first hit")
	}
	if !errorLimitHit(req, "s-el", "9.9.9.9", 404, cfg, nil, nil, now) {
		t.Fatal("should ban at threshold")
	}
	if !memBans.active("s-el|9.9.9.9", now.Add(time.Second)) {
		t.Fatal("mem ban not active")
	}
	if memBans.active("s-el|9.9.9.9", now.Add(2*time.Minute)) {
		t.Fatal("mem ban did not expire")
	}

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	ra := resolvedWafAction{message: "blocked", customBlockPage: "<h1>stop {{reason}}</h1><p>{{request_id}}</p>"}
	renderBlockResponse(c, &ra, "<script>x</script>", "req-1")
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "&lt;script&gt;x&lt;/script&gt;")
	assert.NotContains(t, w.Body.String(), "<script>x</script>")
	assert.Contains(t, w.Header().Get("Content-Type"), "text/html")
}

func TestMathChallengeFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	siteID := "site-math"
	now := time.Unix(1_800_000_000, 0)
	ext := &wafconf.ExtConfig{Challenge: &wafconf.ChallengeConfig{Mode: "math", Title: "Verify", Message: "Solve it"}}
	// 首次 GET 渲染题目页
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
	serveWafChallengeExt(c, siteID, "r1", ext, now)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "__ps_math_token")
	assert.Contains(t, w.Body.String(), "Verify")

	// 求出答案并 POST
	page := w.Body.String()
	start := strings.Index(page, `name="__ps_math_token" value="`)
	assert.Greater(t, start, 0)
	rest := page[start+len(`name="__ps_math_token" value="`):]
	tok := rest[:strings.Index(rest, `"`)]
	parts := strings.Split(tok, ".")
	ans, _ := strconv.Atoi(parts[1])
	form := url.Values{"__ps_math_token": {tok}, "__ps_math_answer": {strconv.Itoa(ans)}}
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	req2 := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(form.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c2.Request = req2
	trySolveMathChallenge(c2, siteID, ext, now)
	assert.Equal(t, http.StatusSeeOther, w2.Code)
	cookies := w2.Result().Cookies()
	assert.NotEmpty(t, cookies)
	// 取 cooki 验证通过
	req3 := httptest.NewRequest(http.MethodGet, "/x", nil)
	req3.AddCookie(cookies[0])
	assert.True(t, verifyWafChallengeMode(req3, siteID, "math", now))
}

func TestCookieChallengeAndConditional(t *testing.T) {
	siteID := "site-ck"
	now := time.Unix(1_800_000_000, 0)
	exp := now.Unix() + 3600
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: wafChallengeCookie, Value: strconv.FormatInt(exp, 10) + "." + fnv8(siteID+"|"+strconv.FormatInt(exp, 10)+"|ck")})
	assert.True(t, verifyWafChallengeMode(req, siteID, "cookie", now))

	ext := &wafconf.ExtConfig{ConditionalChallenges: []wafconf.ConditionalRule{
		{Name: "only-api", Paths: []string{`^/api/`}, Methods: []string{"POST"}},
	}}
	apiPost := httptest.NewRequest(http.MethodPost, "/api/order", nil)
	assert.True(t, shouldChallenge(apiPost, "s1", ext, "1.1.1.1"))
	getHome := httptest.NewRequest(http.MethodGet, "/", nil)
	assert.False(t, shouldChallenge(getHome, "s1", ext, "1.1.1.1"))

	extEx := &wafconf.ExtConfig{ConditionalChallenges: []wafconf.ConditionalRule{
		{Name: "skip-bot", UAKeyword: "bot", Exclude: true},
		{Name: "all", Paths: []string{`.*`}},
	}}
	botReq := httptest.NewRequest(http.MethodGet, "/", nil)
	botReq.Header.Set("User-Agent", "Googlebot")
	assert.False(t, shouldChallenge(botReq, "s1", extEx, "1.1.1.1"))
}
