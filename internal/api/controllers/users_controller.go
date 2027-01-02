package controllers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/auth"
)

// ListUsers 列出用户（SL-81，仅管理员）
func (c *AuthController) ListUsers(ctx *gin.Context) {
	users, err := c.userManager.ListUsers()
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{"users": users, "total": len(users)}})
}

// CreateUser 创建用户（SL-81）
func (c *AuthController) CreateUser(ctx *gin.Context) {
	var req struct {
		Username string `json:"username" binding:"required"`
		Password string `json:"password" binding:"required"`
		Role     string `json:"role"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Username) > 64 {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "username must be 1-64 chars"})
		return
	}
	role := auth.NormalizeRole(req.Role)
	if req.Role == "" {
		role = auth.RoleOperator
	}
	user, err := c.userManager.CreateUserWithRole(req.Username, req.Password, role)
	if err != nil {
		if err == auth.ErrUserExists {
			ctx.JSON(http.StatusConflict, gin.H{"code": 409, "message": "username already exists"})
			return
		}
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	user.Password = ""
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "user created", "data": user})
}

// UpdateUser 修改用户角色/启停状态（SL-81/82）
func (c *AuthController) UpdateUser(ctx *gin.Context) {
	id := ctx.Param("id")
	var req struct {
		Role     string `json:"role"`
		Disabled *bool  `json:"disabled"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	u, err := c.userManager.GetUserByID(id)
	if err != nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "user not found"})
		return
	}
	// 保护：不允许停用或降级最后一个启用中的管理员
	if u.Role == auth.RoleAdmin && !u.Disabled &&
		((req.Disabled != nil && *req.Disabled) || (req.Role != "" && auth.NormalizeRole(req.Role) != auth.RoleAdmin)) {
		if c.userManager.CountAdmins() <= 1 {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "cannot demote or disable the last admin"})
			return
		}
	}
	if err := c.userManager.UpdateUserRole(id, req.Role, req.Disabled); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "user updated"})
}

// DeleteUser 删除用户（SL-81）
func (c *AuthController) DeleteUser(ctx *gin.Context) {
	id := ctx.Param("id")
	u, err := c.userManager.GetUserByID(id)
	if err != nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "user not found"})
		return
	}
	if u.Role == auth.RoleAdmin && !u.Disabled && c.userManager.CountAdmins() <= 1 {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "cannot delete the last admin"})
		return
	}
	if err := c.userManager.DeleteUser(id); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "user deleted"})
}
