package controllers

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/audit"
)

// AuditController 管理员操作日志查询与导出（SL-83 / SL-94）
type AuditController struct {
	logger *audit.Logger
}

func NewAuditController(logger *audit.Logger) *AuditController {
	return &AuditController{logger: logger}
}

// AuditMiddleware 记录所有写操作（非 GET/HEAD/OPTIONS）到审计日志。
// 覆盖所有受保护管理接口，解决此前仅 auth 控制器 6 处接线导致写操作无审计的问题。
func AuditMiddleware(logger *audit.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		if logger == nil {
			c.Next()
			return
		}
		m := c.Request.Method
		if m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions {
			c.Next()
			return
		}
		path := c.Request.URL.Path
		// 登录/登出由 AuthController 自行记录，避免重复
		if strings.HasPrefix(path, "/api/v1/auth/") || strings.HasPrefix(path, "/api/v1/2fa/") {
			c.Next()
			return
		}
		c.Next()
		status := "success"
		severity := audit.SeverityInfo
		if c.Writer.Status() >= 400 {
			status = "failed"
			severity = audit.SeverityWarning
		}
		userID := c.GetString("username")
		if userID == "" {
			userID = c.GetString("user_id")
		}
		logger.Log(audit.Entry{
			UserID:   userID,
			Action:   audit.Action("api." + strings.ToLower(m)),
			Resource: path,
			Detail:   fmt.Sprintf("%s %s -> %d", m, path, c.Writer.Status()),
			Severity: severity,
			ClientIP: c.ClientIP(),
			Status:   status,
		})
	}
}

// ListAuditLogs 查询审计日志：GET /system/audit-logs?user_id=&action=&status=&limit=
func (c *AuditController) ListAuditLogs(ctx *gin.Context) {
	if c.logger == nil {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "audit logger unavailable"})
		return
	}
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	opts := audit.QueryOptions{
		UserID:   ctx.Query("user_id"),
		Action:   audit.Action(ctx.Query("action")),
		Resource: ctx.Query("resource"),
		Status:   ctx.Query("status"),
		Limit:    limit,
	}
	if since := ctx.Query("since"); since != "" {
		if t, err := time.Parse(time.RFC3339, since); err == nil {
			opts.Since = t
		}
	}
	entries, err := c.logger.Query(opts)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{"items": entries, "total": len(entries)}})
}

// ExportAuditLogs 导出审计日志（SL-94）：GET /system/audit-logs/export?format=csv|json
func (c *AuditController) ExportAuditLogs(ctx *gin.Context) {
	if c.logger == nil {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "audit logger unavailable"})
		return
	}
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "1000"))
	if limit <= 0 || limit > 5000 {
		limit = 1000
	}
	entries, err := c.logger.Query(audit.QueryOptions{Limit: limit})
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	if strings.EqualFold(ctx.Query("format"), "csv") {
		ctx.Header("Content-Type", "text/csv; charset=utf-8")
		ctx.Header("Content-Disposition", "attachment; filename=audit_logs.csv")
		ctx.Status(http.StatusOK)
		w := csv.NewWriter(ctx.Writer)
		_ = w.Write([]string{"timestamp", "user_id", "action", "resource", "detail", "severity", "status", "client_ip"})
		for _, e := range entries {
			_ = w.Write([]string{e.Timestamp.Format(time.RFC3339), e.UserID, string(e.Action), e.Resource, e.Detail, string(e.Severity), e.Status, e.ClientIP})
		}
		w.Flush()
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{"items": entries, "total": len(entries)}})
}

// Middleware 供路由注册使用
func (c *AuditController) Middleware() gin.HandlerFunc {
	return AuditMiddleware(c.logger)
}
