package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"prerender-shield/internal/screen"
)

func snapshotTotals() (requests, blocked, bytes int64) {
	snap := screen.Default.Snapshot(5)
	for _, p := range snap.Points {
		requests += p.Requests
		blocked += p.Blocked
		bytes += int64(p.Bytes)
	}
	return
}

func TestScreenMetricsMiddleware_RecordsNormalAndBlocked(t *testing.T) {
	gin.SetMode(gin.TestMode)
	screen.Default.Reset()

	r := gin.New()
	r.Use(ScreenMetricsMiddleware("site-1"))
	r.GET("/ok", func(c *gin.Context) {
		c.String(http.StatusOK, "hello")
	})
	r.GET("/blocked", func(c *gin.Context) {
		c.Set(ContextKeyWafBlocked, true)
		c.Set(ContextKeyWafRuleID, "sql-1")
		c.Set(ContextKeyWafReason, "SQL Injection")
		c.JSON(http.StatusForbidden, gin.H{"code": 403})
	})
	// 仅返回 403 且带规则上下文（未显式设置 blocked）也应该按拦截统计
	r.GET("/blocked-fallback", func(c *gin.Context) {
		c.Set(ContextKeyWafRuleID, "xss-1")
		c.JSON(http.StatusForbidden, gin.H{"code": 403})
	})

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ok", nil))
	requests, blocked, bytes := snapshotTotals()
	assert.Equal(t, int64(1), requests)
	assert.Equal(t, int64(0), blocked)
	assert.Greater(t, bytes, int64(0))

	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/blocked", nil))
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/blocked-fallback", nil))
	requests, blocked, _ = snapshotTotals()
	assert.Equal(t, int64(3), requests)
	assert.Equal(t, int64(2), blocked)
}

func TestScreenMetricsMiddleware_RecordsPanickedRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	screen.Default.Reset()

	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(ScreenMetricsMiddleware("site-1"))
	r.GET("/panic", func(c *gin.Context) {
		panic("boom")
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/panic", nil))
	assert.Equal(t, http.StatusInternalServerError, w.Code)

	requests, blocked, _ := snapshotTotals()
	assert.Equal(t, int64(1), requests, "panicked request should still be counted")
	assert.Equal(t, int64(0), blocked)
}
