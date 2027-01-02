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

	"prerender-shield/internal/auth"
	"prerender-shield/internal/firewall/rulepack"
	"prerender-shield/internal/models"
	"prerender-shield/internal/repository"
)

func TestTokenControllerCRUDAndOpenAPI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := auth.NewMemoryTokenStore()
	tc := NewTokenController(store)
	r := gin.New()
	r.GET("/tokens", tc.List)
	r.POST("/tokens", tc.Create)
	r.DELETE("/tokens/:id", tc.Delete)
	r.GET("/openapi.json", tc.OpenAPI)

	body, _ := json.Marshal(map[string]interface{}{"name": "ci", "scopes": []string{"read"}})
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/tokens", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		Data struct {
			Token  string           `json:"token"`
			Record auth.TokenRecord `json:"record"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotEmpty(t, resp.Data.Token)
	require.NotEmpty(t, resp.Data.Record.ID)

	// 列表不泄露 hash
	wl := httptest.NewRecorder()
	r.ServeHTTP(wl, httptest.NewRequest("GET", "/tokens", nil))
	assert.Contains(t, wl.Body.String(), `"name":"ci"`)
	assert.NotContains(t, wl.Body.String(), resp.Data.Token)

	// 非法 scope
	bad, _ := json.Marshal(map[string]interface{}{"name": "x", "scopes": []string{"root"}})
	wb := httptest.NewRecorder()
	reqb, _ := http.NewRequest("POST", "/tokens", bytes.NewBuffer(bad))
	reqb.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wb, reqb)
	assert.Equal(t, http.StatusBadRequest, wb.Code)

	// OpenAPI 3 文档
	wo := httptest.NewRecorder()
	r.ServeHTTP(wo, httptest.NewRequest("GET", "/openapi.json", nil))
	assert.Equal(t, http.StatusOK, wo.Code)
	assert.Contains(t, wo.Body.String(), `"openapi":"3.0.3"`)
	assert.Contains(t, wo.Body.String(), "/api/v1/firewall/rulepack")

	// 删除
	wd := httptest.NewRecorder()
	r.ServeHTTP(wd, httptest.NewRequest("DELETE", "/tokens/"+resp.Data.Record.ID, nil))
	assert.Equal(t, http.StatusOK, wd.Code)
}

func TestReportControllerGenerateAndPeriodic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &auditTestRepo{WafRepositoryInMemory: repository.NewWafRepositoryInMemory()}
	now := time.Now()
	repo.add(models.AccessLog{SiteID: "s1", IPAddress: "1.1.1.1", Method: "GET", RequestPath: "/a", StatusCode: 403, Action: "block", RuleID: "ip_blacklist", CreatedAt: now})
	rc := NewReportController(nil, repo)
	r := gin.New()
	r.GET("/reports/types", rc.Types)
	r.GET("/reports", rc.Generate)
	r.GET("/reports/periodic", rc.Periodic)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/reports?site_id=s1&type=attack_logs", nil))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "attack_logs")
	assert.Contains(t, w.Body.String(), "ip_blacklist")

	wh := httptest.NewRecorder()
	r.ServeHTTP(wh, httptest.NewRequest("GET", "/reports?site_id=s1&type=node&format=html", nil))
	assert.Contains(t, wh.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, wh.Body.String(), "<table>")

	wb := httptest.NewRecorder()
	r.ServeHTTP(wb, httptest.NewRequest("GET", "/reports?site_id=s1&type=bad", nil))
	assert.Equal(t, http.StatusBadRequest, wb.Code)

	wp := httptest.NewRecorder()
	r.ServeHTTP(wp, httptest.NewRequest("GET", "/reports/periodic?period=weekly", nil))
	assert.Equal(t, http.StatusOK, wp.Code)
	assert.Contains(t, wp.Body.String(), "WAF 周报")
}

func TestMCPController(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := repository.NewWafRepositoryInMemory()
	mc := NewMCPController(nil, repo, nil)
	r := gin.New()
	r.POST("/mcp", mc.Handle)
	call := func(payload map[string]interface{}) map[string]interface{} {
		b, _ := json.Marshal(payload)
		w := httptest.NewRecorder()
		req, _ := http.NewRequest("POST", "/mcp", bytes.NewBuffer(b))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		var out map[string]interface{}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	res := call(map[string]interface{}{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	require.NotNil(t, res["result"])
	info := res["result"].(map[string]interface{})["serverInfo"].(map[string]interface{})
	assert.Equal(t, "prerender-shield", info["name"])

	res = call(map[string]interface{}{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	tools := res["result"].(map[string]interface{})["tools"].([]interface{})
	assert.GreaterOrEqual(t, len(tools), 5)

	res = call(map[string]interface{}{"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": map[string]interface{}{"name": "list_sites", "arguments": map[string]interface{}{}}})
	require.NotNil(t, res["result"])
	content := res["result"].(map[string]interface{})["content"].([]interface{})
	assert.Contains(t, content[0].(map[string]interface{})["text"], "[")

	// 无 Redis 时封禁工具返回 isError
	res = call(map[string]interface{}{"jsonrpc": "2.0", "id": 4, "method": "tools/call", "params": map[string]interface{}{"name": "ban_ip", "arguments": map[string]interface{}{"site_id": "s1", "ip": "1.2.3.4"}}})
	assert.Equal(t, true, res["result"].(map[string]interface{})["isError"])

	res = call(map[string]interface{}{"jsonrpc": "2.0", "id": 5, "method": "unknown"})
	assert.NotNil(t, res["error"])
}

func TestFirewallExtEndpoints(t *testing.T) {
	// 规则包保存 + 查询（回退内存存储）
	pack := rulepack.BuiltinStrict()
	b, _ := json.Marshal(map[string]interface{}{"site_id": "s-rp", "pack": pack})
	gin.SetMode(gin.TestMode)
	fc := NewFirewallController(repository.NewWafRepositoryInMemory())
	r := gin.New()
	r.GET("/rulepack", fc.GetRulePack)
	r.PUT("/rulepack", fc.SaveRulePack)
	r.POST("/rulepack/update", fc.UpdateRulePack)
	r.GET("/ip-groups", fc.GetIPGroups)
	r.PUT("/ip-groups", fc.SaveIPGroups)
	r.GET("/blacklist/logs", fc.GetBlacklistLogs)

	wr := httptest.NewRecorder()
	req2, _ := http.NewRequest("PUT", "/rulepack", bytes.NewBuffer(b))
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wr, req2)
	require.Equal(t, http.StatusOK, wr.Code, wr.Body.String())

	wg := httptest.NewRecorder()
	r.ServeHTTP(wg, httptest.NewRequest("GET", "/rulepack?site_id=s-rp", nil))
	assert.Contains(t, wg.Body.String(), "builtin-strict")

	// 离线导入 + 非法正则拒绝
	badPack, _ := json.Marshal(map[string]interface{}{"site_id": "s-rp", "pack": map[string]interface{}{"name": "bad", "rules": []map[string]string{{"id": "r1", "pattern": "("}}}})
	wb := httptest.NewRecorder()
	reqb, _ := http.NewRequest("PUT", "/rulepack", bytes.NewBuffer(badPack))
	reqb.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wb, reqb)
	assert.Equal(t, http.StatusBadRequest, wb.Code)

	// IP 组保存/读取
	gb, _ := json.Marshal(map[string]interface{}{"site_id": "s-rp", "groups": []map[string]interface{}{{"name": "office", "entries": []string{"10.0.0.0/8"}}}})
	wgs := httptest.NewRecorder()
	reqg, _ := http.NewRequest("PUT", "/ip-groups", bytes.NewBuffer(gb))
	reqg.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wgs, reqg)
	require.Equal(t, http.StatusOK, wgs.Code, wgs.Body.String())
	wgg := httptest.NewRecorder()
	r.ServeHTTP(wgg, httptest.NewRequest("GET", "/ip-groups?site_id=s-rp", nil))
	assert.Contains(t, wgg.Body.String(), "office")
	assert.Contains(t, wgg.Body.String(), "search_engines")

	// 黑白名单日志接口参数校验
	wbl := httptest.NewRecorder()
	r.ServeHTTP(wbl, httptest.NewRequest("GET", "/blacklist/logs", nil))
	assert.Equal(t, http.StatusBadRequest, wbl.Code)
}
