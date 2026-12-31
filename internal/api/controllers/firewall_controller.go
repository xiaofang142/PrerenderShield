package controllers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/config"
	"prerender-shield/internal/logging"
	"prerender-shield/internal/models"
	"prerender-shield/internal/monitoring"
	"prerender-shield/internal/site-handler"
	"prerender-shield/internal/site-server"
)

// WafRepository defines the interface for WAF repository operations
type WafRepository interface {
	GetWafConfigBySiteID(siteID string) (*models.WafConfig, error)
	UpdateWafConfig(config *models.WafConfig) error
	GetAccessLogs(siteID string, page, limit int) ([]models.AccessLog, int64, error)
	GetAttackLogs(siteID string, page, limit int) ([]models.AccessLog, int64, error)
	AddIPToWhitelist(siteID, ip string) error
	AddIPToBlacklist(siteID, ip string) error
	GetBlacklist(siteID string) ([]string, error)
	GetWhitelist(siteID string) ([]string, error)
}

// FirewallControllerDeps 聚合 WAF 开关同步所需的依赖（可选注入，nil 时跳过同步）
type FirewallControllerDeps struct {
	ConfigManager *config.ConfigManager
	SiteServerMgr *siteserver.Manager
	SiteHandler   *sitehandler.Handler
	CrawlerLogMgr *logging.CrawlerLogManager
	VisitLogMgr   *logging.VisitLogManager
	Monitor       *monitoring.Monitor
}

// FirewallController handles WAF configuration requests
type FirewallController struct {
	wafRepo WafRepository
	deps    *FirewallControllerDeps
}

// NewFirewallController creates a new FirewallController
func NewFirewallController(wafRepo WafRepository) *FirewallController {
	return &FirewallController{
		wafRepo: wafRepo,
	}
}

// SetDeps 注入 WAF 开关同步依赖（R12-BUG-2）
func (c *FirewallController) SetDeps(deps *FirewallControllerDeps) {
	c.deps = deps
}

// GetWafConfig returns the WAF configuration for a site
func (c *FirewallController) GetWafConfig(ctx *gin.Context) {
	siteID := ctx.Param("id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "Site ID is required"})
		return
	}

	config, err := c.wafRepo.GetWafConfigBySiteID(siteID)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to get WAF config"})
		return
	}

	if config == nil {
		// Return empty default or 404?
		// Return a default structure if not found, or create one on the fly.
		// For now return empty object
		ctx.JSON(http.StatusOK, gin.H{
			"code":    200,
			"message": "success",
			"data":    gin.H{},
		})
		return
	}

	ctx.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "success",
		"data":    config,
	})
}

// UpdateWafConfig updates the WAF configuration for a site
func (c *FirewallController) UpdateWafConfig(ctx *gin.Context) {
	siteID := ctx.Param("id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "Site ID is required"})
		return
	}

	var req struct {
		Enabled          bool     `json:"enabled"`
		RateLimitCount   int      `json:"rate_limit_count"`
		RateLimitWindow  int      `json:"rate_limit_window"`
		BlockedCountries []string `json:"blocked_countries"`
		WhitelistIPs     []string `json:"whitelist_ips"`
		BlacklistIPs     []string `json:"blacklist_ips"`
		CustomBlockPage  string   `json:"custom_block_page"`
		// 运行模式与命中动作（WAF-01/02）：空值表示保持原配置
		Mode        string `json:"mode"`
		Action      string `json:"action"`
		RedirectURL string `json:"redirect_url"`
	}

	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}

	// 校验运行模式 / 命中动作取值
	switch strings.ToLower(strings.TrimSpace(req.Mode)) {
	case "", "block", "observe":
	default:
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "mode must be block or observe"})
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", "block", "log", "challenge", "redirect":
	default:
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "action must be block, log, challenge or redirect"})
		return
	}
	if strings.EqualFold(strings.TrimSpace(req.Action), "redirect") && strings.TrimSpace(req.RedirectURL) == "" &&
		!strings.EqualFold(strings.TrimSpace(req.Mode), "observe") {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "redirect_url is required when action=redirect"})
		return
	}

	// 1. Get or Create WafConfig
	config, err := c.wafRepo.GetWafConfigBySiteID(siteID)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check existing config"})
		return
	}

	if config == nil {
		config = &models.WafConfig{
			SiteID: siteID,
		}
		// Create immediately to ensure ID is generated if needed,
		// but UpdateWafConfig below will save it anyway.
	}

	// 2. Update fields
	config.Enabled = req.Enabled
	config.RateLimitCount = req.RateLimitCount
	config.RateLimitWindow = req.RateLimitWindow
	config.CustomBlockPage = req.CustomBlockPage
	if m := strings.ToLower(strings.TrimSpace(req.Mode)); m != "" {
		config.Mode = m
	}
	if a := strings.ToLower(strings.TrimSpace(req.Action)); a != "" {
		config.Action = a
	}
	if u := strings.TrimSpace(req.RedirectURL); u != "" {
		config.RedirectURL = u
	}

	// Update Relations
	// Blocked Countries
	var blockedCountries []models.BlockedCountry
	for _, code := range req.BlockedCountries {
		blockedCountries = append(blockedCountries, models.BlockedCountry{
			CountryCode: code,
			WafConfigID: config.ID,
		})
	}
	config.BlockedCountries = blockedCountries

	// Whitelist IPs
	var whitelistIPs []models.IPWhitelist
	for _, ip := range req.WhitelistIPs {
		whitelistIPs = append(whitelistIPs, models.IPWhitelist{
			IPAddress:   ip,
			WafConfigID: config.ID,
		})
	}
	config.IPWhitelist = whitelistIPs

	// Blacklist IPs
	var blacklistIPs []models.IPBlacklist
	for _, ip := range req.BlacklistIPs {
		blacklistIPs = append(blacklistIPs, models.IPBlacklist{
			IPAddress:   ip,
			WafConfigID: config.ID,
		})
	}
	config.IPBlacklist = blacklistIPs

	if err := c.wafRepo.UpdateWafConfig(config); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to update WAF config"})
		return
	}

	// R12-BUG-2 修复：同步 site.Firewall.Enabled（WAF 引擎创建门禁与中间件门禁的内存态）
	// 并重启站点处理器，保证 UI 开关即时生效（复用 push 配置的 Mutate→Save→重启模式）。
	c.syncSiteFirewallEnabled(siteID, req.Enabled)

	// Refetch to return full object
	updatedConfig, _ := c.wafRepo.GetWafConfigBySiteID(siteID)

	ctx.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "success",
		"data":    updatedConfig,
	})
}

// syncSiteFirewallEnabled 将 wafRepo 的 Enabled 同步回站点配置并重启该站点处理器。
// 失败不阻断响应（wafRepo 已保存成功），仅记日志——下次重启处理器仍会对齐。
func (c *FirewallController) syncSiteFirewallEnabled(siteID string, enabled bool) {
	if c.deps == nil {
		return
	}
	cm := c.deps.ConfigManager
	sm := c.deps.SiteServerMgr
	sh := c.deps.SiteHandler
	if cm == nil || sm == nil || sh == nil {
		return
	}
	cfg := cm.GetConfig()
	var updatedSite *config.SiteConfig
	for i, s := range cfg.Sites {
		if s.ID == siteID {
			cfg.Sites[i].Firewall.Enabled = enabled
			updatedSite = &cfg.Sites[i]
			break
		}
	}
	if updatedSite == nil {
		return
	}
	if err := cm.SaveConfig(); err != nil {
		logging.DefaultLogger.Warn("syncSiteFirewallEnabled: save config failed: %v", err)
		return
	}
	if _, exists := sm.GetSiteServer(siteID); exists {
		_ = sm.StopSiteServer(siteID)
	}
	sm.StartSiteServer(*updatedSite, cfg.Server.Address, cfg.Dirs.StaticDir, c.deps.CrawlerLogMgr, sh.CreateSiteHandler(*updatedSite, c.deps.CrawlerLogMgr, c.deps.VisitLogMgr, c.deps.Monitor, cfg.Dirs.StaticDir))
}

// GetAccessLogs returns access logs
func (c *FirewallController) GetAccessLogs(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	pageStr := ctx.DefaultQuery("page", "1")
	limitStr := ctx.DefaultQuery("limit", "20")

	page, _ := strconv.Atoi(pageStr)
	limit, _ := strconv.Atoi(limitStr)

	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}

	logs, total, err := c.wafRepo.GetAccessLogs(siteID, page, limit)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to get logs"})
		return
	}

	ctx.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "success",
		"data": gin.H{
			"logs":  logs,
			"total": total,
			"page":  page,
			"limit": limit,
		},
	})
}

// GetAttackLogs returns attack logs
func (c *FirewallController) GetAttackLogs(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	pageStr := ctx.DefaultQuery("page", "1")
	limitStr := ctx.DefaultQuery("limit", "20")

	page, _ := strconv.Atoi(pageStr)
	limit, _ := strconv.Atoi(limitStr)

	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 20
	}

	logs, total, err := c.wafRepo.GetAttackLogs(siteID, page, limit)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to get attack logs"})
		return
	}

	ctx.JSON(http.StatusOK, gin.H{
		"code":    200,
		"message": "success",
		"data": gin.H{
			"logs":  logs,
			"total": total,
			"page":  page,
			"limit": limit,
		},
	})
}

// GetBlacklist returns the blacklist IPs for a site
func (c *FirewallController) GetBlacklist(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}

	ips, err := c.wafRepo.GetBlacklist(siteID)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to fetch blacklist"})
		return
	}

	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": ips})
}

// GetWhitelist returns the whitelist IPs for a site
func (c *FirewallController) GetWhitelist(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}

	ips, err := c.wafRepo.GetWhitelist(siteID)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to fetch whitelist"})
		return
	}

	ctx.JSON(http.StatusOK, gin.H{"code": 200, "data": ips})
}

// AddToWhitelist adds an IP to the whitelist
func (c *FirewallController) AddToWhitelist(ctx *gin.Context) {
	var req struct {
		SiteID string `json:"site_id"`
		IP     string `json:"ip"`
	}

	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}

	if req.SiteID == "" || req.IP == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "Site ID and IP are required"})
		return
	}

	if err := c.wafRepo.AddIPToWhitelist(req.SiteID, req.IP); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to add to whitelist"})
		return
	}

	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success"})
}

// AddToBlacklist adds an IP to the blacklist
func (c *FirewallController) AddToBlacklist(ctx *gin.Context) {
	var req struct {
		SiteID string `json:"site_id"`
		IP     string `json:"ip"`
	}

	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}

	if req.SiteID == "" || req.IP == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "Site ID and IP are required"})
		return
	}

	if err := c.wafRepo.AddIPToBlacklist(req.SiteID, req.IP); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to add to blacklist"})
		return
	}

	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success"})
}

// ExportLogs 导出访问日志为CSV
func (c *FirewallController) ExportLogs(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		siteID = "default"
	}

	logs, _, err := c.wafRepo.GetAccessLogs(siteID, 1, 1000)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to fetch logs"})
		return
	}

	ctx.Header("Content-Type", "text/csv")
	ctx.Header("Content-Disposition", "attachment;filename=access_logs.csv")
	ctx.String(http.StatusOK, "ID,IP,Method,Path,Status,Action,Reason,CreatedAt\n")
	for _, log := range logs {
		ctx.String(http.StatusOK, "%s,%s,%s,%s,%d,%s,%s,%s\n",
			log.ID, log.IPAddress, log.Method, log.RequestPath,
			log.StatusCode, log.Action, log.Reason, log.CreatedAt.Format("2006-01-02 15:04:05"))
	}
}

// NewFirewallControllerWithDeps 创建带同步依赖的控制器（R12-BUG-2）
func NewFirewallControllerWithDeps(wafRepo WafRepository, deps *FirewallControllerDeps) *FirewallController {
	return &FirewallController{
		wafRepo: wafRepo,
		deps:    deps,
	}
}
