package auth

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// RBACMiddleware 基于角色的访问控制（SL-82）：
//   - admin：全部权限
//   - operator：可读写运维 API，但不可管理用户（/users）与配置同步导入（/system/sync/import）
//   - viewer：仅只读（GET/HEAD/OPTIONS）
//
// 角色来源于 JWT 鉴权后写入上下文的 role；未设置时按 admin 兼容旧行为。
func RBACMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		role, _ := c.Get("role")
		r, _ := role.(string)
		if r == "" {
			r = RoleAdmin
		}
		path := c.Request.URL.Path
		method := c.Request.Method
		if c.GetString("auth_via") == "api_token" {
			c.Next()
			return
		}
		switch r {
		case RoleAdmin:
			c.Next()
			return
		case RoleOperator:
			// 用户管理与配置同步导入仅管理员
			if strings.HasPrefix(path, "/api/v1/users") ||
				(path == "/api/v1/system/sync/import" && method == http.MethodPost) ||
				strings.HasPrefix(path, "/api/v1/system/api-tokens") {
				c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "admin role required"})
				c.Abort()
				return
			}
			c.Next()
			return
		case RoleViewer:
			if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
				c.Next()
				return
			}
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "read-only role: write operation not allowed"})
			c.Abort()
			return
		default:
			c.JSON(http.StatusForbidden, gin.H{"code": 403, "message": "unknown role"})
			c.Abort()
			return
		}
	}
}
