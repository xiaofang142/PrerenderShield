package controllers

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pquerna/otp/totp"
	"prerender-shield/internal/siteauth"
)

// SiteAuthController 站点访问认证管理 API（SL-30~41）
type SiteAuthController struct {
	store siteauth.Store
}

// NewSiteAuthController 创建站点认证控制器
func NewSiteAuthController(store siteauth.Store) *SiteAuthController {
	return &SiteAuthController{store: store}
}

// GetConfig GET /sites/:id/siteauth
func (c *SiteAuthController) GetConfig(ctx *gin.Context) {
	cfg, err := c.store.Get(ctx.Param("id"))
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "failed to load site auth config"})
		return
	}
	if cfg == nil {
		ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"enabled": false}})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": cfg.Sanitized()})
}

// UpdateConfig PUT /sites/:id/siteauth
func (c *SiteAuthController) UpdateConfig(ctx *gin.Context) {
	siteID := ctx.Param("id")
	var in siteauth.Config
	if err := ctx.ShouldBindJSON(&in); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if err := in.Validate(); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	// 保留既有访客（密码哈希/审批状态/TOTP）；请求未带 visitors 时沿用旧值
	old, _ := c.store.Get(siteID)
	if old != nil {
		if strings.TrimSpace(in.SessionSecret) == "" {
			in.SessionSecret = old.SessionSecret
		}
		if in.Visitors == nil {
			in.Visitors = old.Visitors
		} else {
			// 空密码=保持旧哈希
			for i := range in.Visitors {
				if in.Visitors[i].Password == "" {
					if ov := old.FindVisitor(in.Visitors[i].Username); ov != nil {
						in.Visitors[i].Password = ov.Password
						if in.Visitors[i].TOTPSecret == "" {
							in.Visitors[i].TOTPSecret = ov.TOTPSecret
							in.Visitors[i].TOTPEnabled = ov.TOTPEnabled
						}
					}
				}
				if in.Visitors[i].Status == "" {
					in.Visitors[i].Status = "pending"
				}
				if in.Visitors[i].CreatedAt.IsZero() {
					in.Visitors[i].CreatedAt = time.Now()
				}
			}
		}
	}
	if err := c.store.Save(siteID, &in); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": in.Sanitized()})
}

// ListVisitors GET /sites/:id/siteauth/visitors
func (c *SiteAuthController) ListVisitors(ctx *gin.Context) {
	cfg, _ := c.store.Get(ctx.Param("id"))
	if cfg == nil {
		ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": []siteauth.Visitor{}})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": cfg.Sanitized().Visitors})
}

// CreateVisitor POST /sites/:id/siteauth/visitors
func (c *SiteAuthController) CreateVisitor(ctx *gin.Context) {
	siteID := ctx.Param("id")
	cfg, err := c.store.Get(siteID)
	if err != nil || cfg == nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site auth config not initialized"})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Email    string `json:"email"`
		Approved bool   `json:"approved"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Username) == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "username is required"})
		return
	}
	if cfg.FindVisitor(req.Username) != nil {
		ctx.JSON(http.StatusConflict, gin.H{"code": 409, "message": "visitor already exists"})
		return
	}
	hash := ""
	if req.Password != "" {
		h, err := siteauth.HashPassword(req.Password)
		if err != nil {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
			return
		}
		hash = h
	}
	status := "pending"
	if req.Approved {
		status = "approved"
	}
	cfg.Visitors = append(cfg.Visitors, siteauth.Visitor{
		Username: req.Username, Password: hash, Email: req.Email, Status: status, CreatedAt: time.Now(),
	})
	if err := c.store.Save(siteID, cfg); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": cfg.Sanitized().Visitors})
}

// ApproveVisitor POST /sites/:id/siteauth/visitors/:username/approve
func (c *SiteAuthController) ApproveVisitor(ctx *gin.Context) { c.setVisitorStatus(ctx, "approve") }

// RejectVisitor POST /sites/:id/siteauth/visitors/:username/reject
func (c *SiteAuthController) RejectVisitor(ctx *gin.Context) { c.setVisitorStatus(ctx, "reject") }

func (c *SiteAuthController) setVisitorStatus(ctx *gin.Context, action string) {
	siteID := ctx.Param("id")
	username := ctx.Param("username")
	cfg, err := c.store.Get(siteID)
	if err != nil || cfg == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "not found"})
		return
	}
	v := cfg.FindVisitor(username)
	if v == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "visitor not found"})
		return
	}
	switch action {
	case "approve":
		v.Status = "approved"
	case "reject":
		v.Status = "rejected"
	default:
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "action must be approve or reject"})
		return
	}
	if err := c.store.Save(siteID, cfg); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": cfg.Sanitized().Visitors})
}

// DeleteVisitor DELETE /sites/:id/siteauth/visitors/:username
func (c *SiteAuthController) DeleteVisitor(ctx *gin.Context) {
	siteID := ctx.Param("id")
	username := ctx.Param("username")
	cfg, err := c.store.Get(siteID)
	if err != nil || cfg == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "not found"})
		return
	}
	kept := cfg.Visitors[:0]
	found := false
	for _, v := range cfg.Visitors {
		if v.Username == username {
			found = true
			continue
		}
		kept = append(kept, v)
	}
	if !found {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "visitor not found"})
		return
	}
	cfg.Visitors = kept
	if err := c.store.Save(siteID, cfg); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": cfg.Sanitized().Visitors})
}

// ResetPassword POST /sites/:id/siteauth/visitors/:username/password
func (c *SiteAuthController) ResetPassword(ctx *gin.Context) {
	siteID := ctx.Param("id")
	username := ctx.Param("username")
	var req struct {
		Password string `json:"password"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil || req.Password == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "password is required"})
		return
	}
	cfg, _ := c.store.Get(siteID)
	if cfg == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "not found"})
		return
	}
	v := cfg.FindVisitor(username)
	if v == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "visitor not found"})
		return
	}
	h, err := siteauth.HashPassword(req.Password)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	v.Password = h
	_ = c.store.Save(siteID, cfg)
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "password updated"})
}

// EnableTOTP POST /sites/:id/siteauth/visitors/:username/totp
func (c *SiteAuthController) EnableTOTP(ctx *gin.Context) {
	siteID := ctx.Param("id")
	username := ctx.Param("username")
	cfg, _ := c.store.Get(siteID)
	if cfg == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "not found"})
		return
	}
	v := cfg.FindVisitor(username)
	if v == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "visitor not found"})
		return
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "PrerenderShield", AccountName: username})
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	v.TOTPSecret = key.Secret()
	v.TOTPEnabled = true
	_ = c.store.Save(siteID, cfg)
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"secret": key.Secret(), "otpauth_url": key.URL()}})
}

// Verify POST /sites/:id/siteauth/verify — 管理员调试：校验账密（不设置 Cookie）
func (c *SiteAuthController) Verify(ctx *gin.Context) {
	siteID := ctx.Param("id")
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	cfg, _ := c.store.Get(siteID)
	ok := false
	if cfg != nil {
		if v := cfg.FindVisitor(req.Username); v != nil && v.Status == "approved" {
			ok = siteauth.VerifyPassword(v.Password, req.Password)
		}
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": gin.H{"valid": ok}})
}
