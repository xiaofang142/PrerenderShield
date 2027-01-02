package controllers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/auth"
)

// TokenController 分级 API Token 管理（SL-86）
type TokenController struct {
	store auth.TokenStore
}

func NewTokenController(store auth.TokenStore) *TokenController {
	return &TokenController{store: store}
}

func (c *TokenController) List(ctx *gin.Context) {
	recs, err := c.store.List()
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{"tokens": recs}})
}

func (c *TokenController) Create(ctx *gin.Context) {
	var req struct {
		Name   string   `json:"name" binding:"required"`
		Scopes []string `json:"scopes"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "name is required"})
		return
	}
	if len(req.Scopes) == 0 {
		req.Scopes = []string{auth.TokenScopeRead}
	}
	scopes, err := auth.ValidateScopes(req.Scopes)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	raw, rec, err := c.store.Create(strings.TrimSpace(req.Name), scopes)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	// 原文仅创建时返回一次
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "token created", "data": gin.H{"token": raw, "record": rec}})
}

func (c *TokenController) Delete(ctx *gin.Context) {
	id := ctx.Param("id")
	if err := c.store.Delete(id); err != nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "token deleted"})
}

// OpenAPI 输出 OpenAPI 3.0 规范（SL-86）
func (c *TokenController) OpenAPI(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, BuildOpenAPISpec())
}

// BuildOpenAPISpec 构建覆盖主要管理接口的 OpenAPI 3.0 文档
func BuildOpenAPISpec() map[string]interface{} {
	op := func(summary, tag string) map[string]interface{} {
		return map[string]interface{}{
			"summary": summary,
			"tags":    []string{tag},
			"responses": map[string]interface{}{
				"200": map[string]interface{}{"description": "OK"},
			},
		}
	}
	paths := map[string]interface{}{
		"/api/v1/health":                map[string]interface{}{"get": op("健康检查", "system")},
		"/api/v1/auth/login":            map[string]interface{}{"post": op("登录", "auth")},
		"/api/v1/sites":                 map[string]interface{}{"get": op("站点列表", "sites"), "post": op("创建站点", "sites")},
		"/api/v1/sites/{id}/waf":        map[string]interface{}{"get": op("读取 WAF 配置", "waf"), "put": op("更新 WAF 配置", "waf")},
		"/api/v1/logs":                  map[string]interface{}{"get": op("访问日志", "logs")},
		"/api/v1/logs/export":           map[string]interface{}{"get": op("导出访问日志 CSV", "logs")},
		"/api/v1/firewall/rules":        map[string]interface{}{"get": op("自定义规则列表", "waf"), "post": op("保存自定义规则", "waf")},
		"/api/v1/firewall/rules/export": map[string]interface{}{"get": op("导出自定义规则", "waf")},
		"/api/v1/firewall/rules/import": map[string]interface{}{"post": op("导入自定义规则", "waf")},
		"/api/v1/firewall/rulepack":     map[string]interface{}{"get": op("规则包状态", "waf"), "put": op("保存规则包", "waf")},
		"/api/v1/firewall/ip-groups":    map[string]interface{}{"get": op("IP 组列表", "waf"), "put": op("保存 IP 组", "waf")},
		"/api/v1/firewall/punishments":  map[string]interface{}{"get": op("处罚列表", "waf"), "post": op("封禁 IP", "waf")},
		"/api/v1/firewall/api-audit":    map[string]interface{}{"get": op("API 审计", "waf")},
		"/api/v1/waf/screen/overview":   map[string]interface{}{"get": op("流量看板", "screen")},
		"/api/v1/waf/screen/dimensions": map[string]interface{}{"get": op("流量维度统计", "screen")},
		"/api/v1/waf/screen/events":     map[string]interface{}{"get": op("安全事件流", "screen")},
		"/api/v1/reports":               map[string]interface{}{"get": op("生成防护报告", "reports")},
		"/api/v1/reports/periodic":      map[string]interface{}{"get": op("周报/月报", "reports")},
		"/api/v1/users":                 map[string]interface{}{"get": op("用户列表", "users"), "post": op("创建用户", "users")},
		"/api/v1/system/api-tokens":     map[string]interface{}{"get": op("API Token 列表", "system"), "post": op("创建 API Token", "system")},
		"/api/v1/system/audit-logs":     map[string]interface{}{"get": op("审计日志查询", "system")},
		"/api/v1/system/sync/export":    map[string]interface{}{"get": op("导出配置快照", "system")},
		"/api/v1/system/sync/import":    map[string]interface{}{"post": op("导入配置快照", "system")},
		"/api/v1/mcp":                   map[string]interface{}{"post": op("MCP JSON-RPC", "mcp")},
	}
	return map[string]interface{}{
		"openapi": "3.0.3",
		"info": map[string]interface{}{
			"title":       "Prerender Shield Management API",
			"version":     "3.3.0",
			"description": "WAF + SEO 预渲染一体化中间件管理接口（JWT 或分级 API Token 鉴权）",
		},
		"servers": []map[string]string{{"url": "/"}},
		"components": map[string]interface{}{
			"securitySchemes": map[string]interface{}{
				"bearerAuth": map[string]interface{}{"type": "http", "scheme": "bearer", "bearerFormat": "JWT 或 pst_ API Token"},
			},
		},
		"security": []map[string]interface{}{{"bearerAuth": []string{}}},
		"paths":    paths,
	}
}
