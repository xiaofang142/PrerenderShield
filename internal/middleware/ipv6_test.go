package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"prerender-shield/internal/config"
	"prerender-shield/internal/models"
)

func TestWafMiddleware_IPv6_BlacklistAndWhitelist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	defer func() { wafLogObserver = nil }()

	site := config.SiteConfig{
		ID: "site-v6",
		Firewall: config.FirewallConfig{
			Enabled:   true,
			Blacklist: []string{"2001:db8::66", "::1"},
			Whitelist: []string{"2001:db8::99"},
		},
	}
	wafLogObserver = func(log models.AccessLog) {}
	router := gin.New()
	router.Use(WafMiddleware(site, nil, nil, nil, nil, nil))
	router.GET("/test", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })

	// 黑名单 IPv6（含压缩形式）应被拦截
	for _, ip := range []string{"2001:db8::66", "::1"} {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.Header.Set("X-Forwarded-For", ip)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusForbidden, w.Code, "ip=%s", ip)
	}

	// 白名单 IPv6 放行（白名单优先于黑名单）
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Forwarded-For", "2001:db8::99")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// 普通 IPv6 放行
	req2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	req2.Header.Set("X-Forwarded-For", "2001:db8::1")
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusOK, w2.Code)
}
