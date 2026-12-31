package controllers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"prerender-shield/internal/firewall/punish"
	"prerender-shield/internal/models"
	"prerender-shield/internal/repository"
)

// auditTestRepo 在内存仓储基础上可写入访问日志，供 API 审计/趋势测试使用
type auditTestRepo struct {
	*repository.WafRepositoryInMemory
	logs []models.AccessLog
}

func (r *auditTestRepo) GetAccessLogs(siteID string, page, limit int) ([]models.AccessLog, int64, error) {
	return r.logs, int64(len(r.logs)), nil
}

func (r *auditTestRepo) add(log models.AccessLog) {
	r.logs = append(r.logs, log)
}

func setupPunishAndAuditRouter() (*gin.Engine, *punish.MemoryStore, *auditTestRepo) {
	gin.SetMode(gin.TestMode)
	wafRepo := &auditTestRepo{WafRepositoryInMemory: repository.NewWafRepositoryInMemory()}
	store := punish.NewMemoryStore()
	controller := NewFirewallController(wafRepo)
	controller.SetDeps(&FirewallControllerDeps{PunishStore: store})

	router := gin.New()
	router.PUT("/sites/:id/waf", controller.UpdateWafConfig)
	router.GET("/firewall/punishments", controller.GetPunishments)
	router.POST("/firewall/punishments", controller.AddPunishment)
	router.DELETE("/firewall/punishments/:ip", controller.DeletePunishment)
	router.GET("/firewall/api-audit", controller.GetAPIAudit)
	router.GET("/firewall/trend", controller.GetTrend)
	return router, store, wafRepo
}

func TestFirewallController_PunishmentsCRUD(t *testing.T) {
	router, _, _ := setupPunishAndAuditRouter()

	// 手动限时封禁
	body, _ := json.Marshal(map[string]interface{}{
		"site_id": "s1", "ip": "203.0.113.9", "permanent": false, "seconds": 120, "reason": "scanner",
	})
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/firewall/punishments", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// 永久封禁
	body2, _ := json.Marshal(map[string]interface{}{"site_id": "s1", "ip": "203.0.113.10", "permanent": true})
	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest("POST", "/firewall/punishments", bytes.NewBuffer(body2))
	req2.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusOK, w2.Code)

	// 列表
	wl := httptest.NewRecorder()
	router.ServeHTTP(wl, httptest.NewRequest("GET", "/firewall/punishments?site_id=s1", nil))
	assert.Equal(t, http.StatusOK, wl.Code)
	var listResp struct {
		Data struct {
			Items []map[string]interface{} `json:"items"`
			Total int                      `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wl.Body.Bytes(), &listResp))
	assert.Equal(t, 2, listResp.Data.Total)
	foundPermanent := false
	for _, it := range listResp.Data.Items {
		if it["ip"] == "203.0.113.10" {
			foundPermanent = true
			assert.Equal(t, true, it["permanent"])
			assert.Equal(t, float64(-1), it["remaining_seconds"])
		}
		if it["ip"] == "203.0.113.9" {
			rs, _ := it["remaining_seconds"].(float64)
			assert.Greater(t, rs, float64(0))
			assert.LessOrEqual(t, rs, float64(120))
		}
	}
	assert.True(t, foundPermanent)

	// 解除
	wd := httptest.NewRecorder()
	router.ServeHTTP(wd, httptest.NewRequest("DELETE", "/firewall/punishments/203.0.113.9?site_id=s1", nil))
	assert.Equal(t, http.StatusOK, wd.Code)

	wl2 := httptest.NewRecorder()
	router.ServeHTTP(wl2, httptest.NewRequest("GET", "/firewall/punishments?site_id=s1", nil))
	require.NoError(t, json.Unmarshal(wl2.Body.Bytes(), &listResp))
	assert.Equal(t, 1, listResp.Data.Total)
}

func TestFirewallController_PunishmentValidation(t *testing.T) {
	router, _, _ := setupPunishAndAuditRouter()

	cases := []map[string]interface{}{
		{"site_id": "s1"}, // 缺 ip
		{"site_id": "s1", "ip": "1.2.3.4", "permanent": false, "seconds": 0}, // 限时缺秒数
		{"site_id": "s1", "ip": "1.2.3.4", "permanent": false, "seconds": 999999999},
	}
	for i, payload := range cases {
		b, _ := json.Marshal(payload)
		w := httptest.NewRecorder()
		req, _ := http.NewRequest("POST", "/firewall/punishments", bytes.NewBuffer(b))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusBadRequest, w.Code, "case %d: %s", i, w.Body.String())
	}

	// site_id 缺失
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/firewall/punishments", nil))
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestFirewallController_WafConfigPunishFields(t *testing.T) {
	router, _, _ := setupPunishAndAuditRouter()

	body, _ := json.Marshal(map[string]interface{}{
		"enabled": true, "mode": "block", "action": "block",
		"punish_enabled": true, "punish_threshold": 3, "punish_window_sec": 30,
		"punish_ban_seconds": 900, "punish_permanent": false,
	})
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("PUT", "/sites/s1/waf", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		Data models.WafConfig `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.True(t, resp.Data.PunishEnabled)
	assert.Equal(t, 3, resp.Data.PunishThreshold)
	assert.Equal(t, 30, resp.Data.PunishWindowSec)
	assert.Equal(t, 900, resp.Data.PunishBanSeconds)

	// 越界校验
	for _, bad := range []map[string]interface{}{
		{"enabled": true, "punish_threshold": 0},
		{"enabled": true, "punish_window_sec": 100000},
		{"enabled": true, "punish_ban_seconds": 0},
	} {
		b, _ := json.Marshal(bad)
		wb := httptest.NewRecorder()
		reqb, _ := http.NewRequest("PUT", "/sites/s1/waf", bytes.NewBuffer(b))
		reqb.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(wb, reqb)
		assert.Equal(t, http.StatusBadRequest, wb.Code, string(b))
	}
}

func TestNormalizeAPIPath(t *testing.T) {
	cases := map[string]string{
		"/api/v1/users/123/profile?x=1":                    "/api/v1/users/{id}/profile",
		"/api/orders/550e8400-e29b-41d4-a716-446655440000": "/api/orders/{uuid}",
		"/api/items/deadbeefdeadbeef":                      "/api/items/{hex}",
		"/v2/search":                                       "/v2/search",
		"":                                                 "/",
	}
	for in, want := range cases {
		if got := NormalizeAPIPath(in); got != want {
			t.Errorf("NormalizeAPIPath(%q)=%q want %q", in, got, want)
		}
	}
}

func TestAggregateAPIAudit(t *testing.T) {
	now := time.Now()
	logs := []models.AccessLog{
		{Method: "GET", RequestPath: "/api/v1/users/1", StatusCode: 200, Action: "allow", CreatedAt: now.Add(-2 * time.Hour)},
		{Method: "GET", RequestPath: "/api/v1/users/2", StatusCode: 200, Action: "allow", CreatedAt: now.Add(-1 * time.Hour)},
		{Method: "POST", RequestPath: "/api/v1/users/3", StatusCode: 403, Action: "block", RuleID: "sensitive_data", Reason: "sensitive data exposure", CreatedAt: now},
		{Method: "GET", RequestPath: "/api/v1/orders/9", StatusCode: 500, Action: "allow", CreatedAt: now},
		{Method: "GET", RequestPath: "/assets/app.js", StatusCode: 200, CreatedAt: now}, // 静态资源排除
	}
	rep := AggregateAPIAudit(logs)
	assert.Equal(t, 4, rep.Window)
	assert.Equal(t, 2, rep.Summary.Endpoints)
	assert.Equal(t, 4, rep.Summary.Requests)
	assert.Equal(t, 1, rep.Summary.Blocked)
	assert.Equal(t, 1, rep.Summary.SensitiveHits)

	top := rep.Items[0]
	assert.Equal(t, "/api/v1/users/{id}", top.Endpoint)
	assert.Equal(t, 3, top.Requests)
	assert.Equal(t, 1, top.Blocked)
	assert.Equal(t, 1, top.SensitiveHits)
	assert.ElementsMatch(t, []string{"GET", "POST"}, top.Methods)
	assert.InDelta(t, 1.0/3.0, top.ErrorRate, 1e-6)

	orders := rep.Items[1]
	assert.Equal(t, "/api/v1/orders/{id}", orders.Endpoint)
	assert.Equal(t, 1, orders.Errors5xx)
}

func TestFirewallController_GetAPIAuditAndTrend(t *testing.T) {
	router, _, repo := setupPunishAndAuditRouter()
	now := time.Now()
	repo.add(models.AccessLog{SiteID: "s1", Method: "GET", RequestPath: "/api/v1/a/1", StatusCode: 200, Action: "allow", CreatedAt: now.Add(-10 * time.Minute)})
	repo.add(models.AccessLog{SiteID: "s1", Method: "GET", RequestPath: "/api/v1/a/2", StatusCode: 403, Action: "block", RuleID: "ip_blacklist", CreatedAt: now})

	wa := httptest.NewRecorder()
	router.ServeHTTP(wa, httptest.NewRequest("GET", "/firewall/api-audit?site_id=s1", nil))
	assert.Equal(t, http.StatusOK, wa.Code)
	var auditResp struct {
		Data APIAuditReport `json:"data"`
	}
	require.NoError(t, json.Unmarshal(wa.Body.Bytes(), &auditResp))
	assert.Equal(t, 1, auditResp.Data.Summary.Endpoints)
	assert.Equal(t, 2, auditResp.Data.Summary.Requests)
	assert.Equal(t, 1, auditResp.Data.Summary.Blocked)

	wt := httptest.NewRecorder()
	router.ServeHTTP(wt, httptest.NewRequest("GET", "/firewall/trend?site_id=s1", nil))
	assert.Equal(t, http.StatusOK, wt.Code)
	assert.Contains(t, wt.Body.String(), "\"points\"")

	// 缺 site_id
	wb := httptest.NewRecorder()
	router.ServeHTTP(wb, httptest.NewRequest("GET", "/firewall/api-audit", nil))
	assert.Equal(t, http.StatusBadRequest, wb.Code)
}
