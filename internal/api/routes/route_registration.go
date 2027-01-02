package routes

import (
	"prerender-shield/internal/auth"

	"github.com/gin-gonic/gin"
)

// RegisterAllRoutes 注册所有 API 路由
func RegisterAllRoutes(ginRouter *gin.Engine, controllers *Controllers, jwtManager *auth.JWTManager, apiTokenProvider func() []string) {
	// 注册 API 路由
	apiGroup := ginRouter.Group("/api/v1")
	{
		// 认证相关 API - 不需要 JWT 验证
		authGroup := apiGroup.Group("/auth")
		{
			// 检查是否是首次运行
			authGroup.GET("/first-run", controllers.AuthController.CheckFirstRun)

			// 用户登录
			authGroup.POST("/login", controllers.AuthController.Login)

			// 用户退出登录
			authGroup.POST("/logout", controllers.AuthController.Logout)

			// 登录验证码（SL-84）：连续失败后登录需应答算术题
			authGroup.GET("/captcha", controllers.AuthController.GetLoginCaptcha)
		}

		// 系统相关 API - 不需要 JWT 验证
		apiGroup.GET("/health", controllers.SystemController.Health)
		apiGroup.GET("/version", controllers.SystemController.Version)

		// SSL 证书管理 API - 部分不需要 JWT 验证
		sslGroup := apiGroup.Group("/ssl")
		{
			// 公开 API - 获取证书状态
			sslGroup.GET("/certificates/:domain", controllers.SSLController.GetCertStatus)
			sslGroup.GET("/certificates", controllers.SSLController.ListCerts)
			sslGroup.GET("/certificates/expiring", controllers.SSLController.GetExpiringCerts)

			// 需要 JWT 验证的 API
			sslGroupProtected := sslGroup.Group("")
			sslGroupProtected.Use(auth.JWTAuthMiddleware(jwtManager, nil))
			{
				// 申请证书
				sslGroupProtected.POST("/certificates", controllers.SSLController.RequestCert)
				// 续签证书
				sslGroupProtected.POST("/certificates/:domain/renew", controllers.SSLController.RenewCert)
				// 删除证书
				sslGroupProtected.DELETE("/certificates/:domain", controllers.SSLController.DeleteCert)
				// 申请通配符证书
				sslGroupProtected.POST("/certificates/wildcard", controllers.SSLController.RequestWildcardCert)
				// 获取续签历史
				sslGroupProtected.GET("/certificates/:domain/renewal-history", controllers.SSLController.GetRenewalHistory)
			}
		}

		// 需要 JWT 验证的 API 组
		protectedGroup := apiGroup.Group("")
		protectedGroup.Use(auth.JWTAuthMiddleware(jwtManager, apiTokenProvider))
		// RBAC（SL-82）与操作审计（SL-83）：所有受保护接口写操作自动记录
		protectedGroup.Use(auth.RBACMiddleware())
		if controllers.AuditController != nil {
			protectedGroup.Use(controllers.AuditController.Middleware())
		}
		{
			// 系统配置 API
			protectedGroup.GET("/system/config", controllers.SystemController.GetSystemConfig)
			protectedGroup.POST("/system/config", controllers.SystemController.UpdateSystemConfig)

			// 备份恢复 API
			protectedGroup.POST("/system/backup", controllers.SystemController.BackupConfig)
			protectedGroup.POST("/system/restore", controllers.SystemController.RestoreConfig)
			protectedGroup.GET("/system/backups", controllers.SystemController.ListBackups)

			// 主从配置同步（SL-63）：导出 / 导入 / 版本比对
			protectedGroup.GET("/system/sync/export", controllers.SyncController.ExportConfig)
			protectedGroup.POST("/system/sync/import", controllers.SyncController.ImportConfig)
			protectedGroup.GET("/system/sync/version", controllers.SyncController.ConfigVersion)

			// 出站代理（SL-91）
			protectedGroup.GET("/system/outbound-proxy", controllers.SystemController.GetOutboundProxy)
			protectedGroup.PUT("/system/outbound-proxy", controllers.SystemController.UpdateOutboundProxy)

			// 用户与 RBAC 管理（SL-81/82）
			protectedGroup.GET("/users", controllers.AuthController.ListUsers)
			protectedGroup.POST("/users", controllers.AuthController.CreateUser)
			protectedGroup.PUT("/users/:id", controllers.AuthController.UpdateUser)
			protectedGroup.DELETE("/users/:id", controllers.AuthController.DeleteUser)

			// 分级 API Token 与 OpenAPI 规范（SL-86）
			protectedGroup.GET("/system/api-tokens", controllers.TokenController.List)
			protectedGroup.POST("/system/api-tokens", controllers.TokenController.Create)
			protectedGroup.DELETE("/system/api-tokens/:id", controllers.TokenController.Delete)
			apiGroup.GET("/openapi.json", controllers.TokenController.OpenAPI)

			// 管理员操作日志与合规审计（SL-83/94）
			protectedGroup.GET("/system/audit-logs", controllers.AuditController.ListAuditLogs)
			protectedGroup.GET("/system/audit-logs/export", controllers.AuditController.ExportAuditLogs)

			// 防护报告与周报/月报（SL-73/74）
			protectedGroup.GET("/reports/types", controllers.ReportController.Types)
			protectedGroup.GET("/reports", controllers.ReportController.Generate)
			protectedGroup.GET("/reports/periodic", controllers.ReportController.Periodic)

			// MCP 服务（SL-87）
			protectedGroup.POST("/mcp", controllers.MCPController.Handle)

			// 修改密码
			protectedGroup.POST("/auth/change-password", controllers.AuthController.ChangePassword)

			// 2FA API (独立前缀避免 Gin 路由冲突)
			protectedGroup.GET("/2fa/status", controllers.AuthController.Get2FAStatus)
			protectedGroup.POST("/2fa/enable", controllers.AuthController.Enable2FA)
			protectedGroup.POST("/2fa/confirm", controllers.AuthController.Confirm2FA)
			protectedGroup.POST("/2fa/disable", controllers.AuthController.Disable2FA)
			// R16-BUG-1：登录第二因子验证 — 公开端点，tmp_token 专用校验在控制器内做
			apiGroup.POST("/2fa/verify", controllers.AuthController.VerifyLogin2FA)

			// 概览 API
			protectedGroup.GET("/overview", controllers.OverviewController.GetOverview)

			// WAF 大屏（浅色流量看板 / 深色态势大屏 / 实时指标）
			protectedGroup.GET("/waf/screen/overview", controllers.ScreenController.GetOverview)
			protectedGroup.GET("/waf/screen/bigscreen", controllers.ScreenController.GetBigScreen)
			protectedGroup.GET("/waf/screen/realtime", controllers.ScreenController.GetRealtime)
			protectedGroup.GET("/waf/screen/dimensions", controllers.ScreenController.GetDimensions)
			protectedGroup.GET("/waf/screen/events", controllers.ScreenController.GetEvents)

			// 监控 API
			protectedGroup.GET("/monitoring/stats", controllers.MonitoringController.GetStats)
			protectedGroup.GET("/monitoring/alerts/history", controllers.MonitoringController.GetAlertHistory)

			// 告警规则 CRUD API
			protectedGroup.GET("/monitoring/alert-rules", controllers.MonitoringController.GetAlertRules)
			protectedGroup.POST("/monitoring/alert-rules", controllers.MonitoringController.SaveAlertRule)
			protectedGroup.DELETE("/monitoring/alert-rules/:id", controllers.MonitoringController.DeleteAlertRule)

			// 告警规则别名路由（兼容前端 /monitoring/alerts/rules）
			protectedGroup.GET("/monitoring/alerts/rules", controllers.MonitoringController.GetAlertRules)
			protectedGroup.POST("/monitoring/alerts/rules", controllers.MonitoringController.SaveAlertRule)

			// 通知渠道 API
			protectedGroup.GET("/monitoring/alerts/channels", controllers.MonitoringController.GetNotificationChannels)
			protectedGroup.POST("/monitoring/alerts/channels", controllers.MonitoringController.SaveNotificationChannels)

			// 防火墙规则 API
			protectedGroup.GET("/firewall/rules", controllers.MonitoringController.GetFirewallRules)
			protectedGroup.POST("/firewall/rules", controllers.MonitoringController.SaveFirewallRules)
			protectedGroup.GET("/firewall/rules/export", controllers.MonitoringController.ExportFirewallRules)
			protectedGroup.POST("/firewall/rules/import", controllers.MonitoringController.ImportFirewallRules)
			protectedGroup.DELETE("/firewall/rules/:id", controllers.MonitoringController.DeleteFirewallRule)

			// 规则包（SL-04/05/09）：查看 / 保存 / 在线更新 / 清除
			protectedGroup.GET("/firewall/rulepack", controllers.FirewallController.GetRulePack)
			protectedGroup.PUT("/firewall/rulepack", controllers.FirewallController.SaveRulePack)
			protectedGroup.POST("/firewall/rulepack/update", controllers.FirewallController.UpdateRulePack)
			protectedGroup.DELETE("/firewall/rulepack", controllers.FirewallController.DeleteRulePack)

			// IP 组（SL-44）：查看 / 保存
			protectedGroup.GET("/firewall/ip-groups", controllers.FirewallController.GetIPGroups)
			protectedGroup.PUT("/firewall/ip-groups", controllers.FirewallController.SaveIPGroups)

			// 黑白名单日志（SL-45）
			protectedGroup.GET("/firewall/blacklist/logs", controllers.FirewallController.GetBlacklistLogs)

			// 访问日志 API
			protectedGroup.GET("/logs", controllers.FirewallController.GetAccessLogs)
			protectedGroup.GET("/logs/export", controllers.FirewallController.ExportLogs)
			protectedGroup.GET("/firewall/attacks", controllers.FirewallController.GetAttackLogs)
			protectedGroup.POST("/firewall/whitelist", controllers.FirewallController.AddToWhitelist)
			protectedGroup.POST("/firewall/blacklist", controllers.FirewallController.AddToBlacklist)
			protectedGroup.GET("/firewall/blacklist", controllers.FirewallController.GetBlacklist)
			protectedGroup.GET("/firewall/whitelist", controllers.FirewallController.GetWhitelist)

			// API 审计（WAF-06）：端点资产清单 + 异常统计 + 近 24h 趋势
			protectedGroup.GET("/firewall/api-audit", controllers.FirewallController.GetAPIAudit)
			protectedGroup.GET("/firewall/trend", controllers.FirewallController.GetTrend)

			// IP 处罚模型（WAF-05）：列表 / 手动封禁 / 解除
			protectedGroup.GET("/firewall/punishments", controllers.FirewallController.GetPunishments)
			protectedGroup.POST("/firewall/punishments", controllers.FirewallController.AddPunishment)
			protectedGroup.DELETE("/firewall/punishments/:ip", controllers.FirewallController.DeletePunishment)

			// 爬虫日志 API
			protectedGroup.GET("/crawler/logs", controllers.CrawlerController.GetCrawlerLogs)
			protectedGroup.GET("/crawler/stats", controllers.CrawlerController.GetCrawlerStats)
			protectedGroup.GET("/crawler/url-stats", controllers.CrawlerController.GetURLStats)

			// SEO API
			seoGroup := protectedGroup.Group("/seo")
			{
				seoGroup.GET("/config", controllers.SEOController.GetSEOConfig)
				seoGroup.PUT("/config", controllers.SEOController.UpdateSEOConfig)
				seoGroup.GET("/sitemap", controllers.SEOController.GetSitemap)
				seoGroup.POST("/sitemap/generate", controllers.SEOController.GenerateSitemap)
				seoGroup.GET("/robots", controllers.SEOController.GetRobotsTxt)
				seoGroup.POST("/robots/generate", controllers.SEOController.GenerateRobotsTxt)
			}

			// 预热 API
			protectedGroup.GET("/preheat/sites", controllers.PreheatController.GetPreheatSites)
			protectedGroup.GET("/preheat/stats", controllers.PreheatController.GetPreheatStats)
			protectedGroup.POST("/preheat/trigger", controllers.PreheatController.TriggerPreheat)
			protectedGroup.GET("/preheat/urls", controllers.PreheatController.GetPreheatUrls)
			protectedGroup.GET("/preheat/task/status", controllers.PreheatController.GetPreheatTaskStatus)
			protectedGroup.GET("/preheat/crawler-headers", controllers.PreheatController.GetCrawlerHeaders)
			protectedGroup.POST("/preheat/clear-cache", controllers.PreheatController.ClearCache)

			// 缓存条目管理 API（单 URL 失效/重渲/列表/删除）
			protectedGroup.POST("/preheat/invalidate", controllers.PreheatController.InvalidateCache)
			protectedGroup.POST("/preheat/recache", controllers.PreheatController.RecacheURL)
			protectedGroup.GET("/preheat/entries", controllers.PreheatController.ListCacheEntries)
			protectedGroup.DELETE("/preheat/entries", controllers.PreheatController.DeleteCacheEntry)

			// 推送 API
			protectedGroup.GET("/push/sites", controllers.PushController.GetSites)
			protectedGroup.GET("/push/stats", controllers.PushController.GetPushStats)
			protectedGroup.GET("/push/logs", controllers.PushController.GetPushLogs)
			protectedGroup.GET("/push/trend", controllers.PushController.GetPushTrend)
			protectedGroup.GET("/push/config", controllers.PushController.GetPushConfig)
			protectedGroup.POST("/push/config", controllers.PushController.UpdatePushConfig)

			// 站点管理 API
			sitesGroup := protectedGroup.Group("/sites")
			{
				// 获取站点列表
				sitesGroup.GET("", controllers.SitesController.GetSites)

				// 获取单个站点信息
				sitesGroup.GET("/:id", controllers.SitesController.GetSite)

				// 获取站点的 Redis 配置（预渲染或推送配置）
				sitesGroup.GET("/:id/config", controllers.SitesController.GetSiteConfig)

				// WAF Configuration
				sitesGroup.GET("/:id/waf", controllers.FirewallController.GetWafConfig)
				sitesGroup.PUT("/:id/waf", controllers.FirewallController.UpdateWafConfig)

				// 站点访问认证（SL-30~41）
				sitesGroup.GET("/:id/siteauth", controllers.SiteAuthController.GetConfig)
				sitesGroup.PUT("/:id/siteauth", controllers.SiteAuthController.UpdateConfig)
				sitesGroup.GET("/:id/siteauth/visitors", controllers.SiteAuthController.ListVisitors)
				sitesGroup.POST("/:id/siteauth/visitors", controllers.SiteAuthController.CreateVisitor)
				sitesGroup.POST("/:id/siteauth/visitors/:username/approve", controllers.SiteAuthController.ApproveVisitor)
				sitesGroup.POST("/:id/siteauth/visitors/:username/reject", controllers.SiteAuthController.RejectVisitor)
				sitesGroup.POST("/:id/siteauth/visitors/:username/password", controllers.SiteAuthController.ResetPassword)
				sitesGroup.POST("/:id/siteauth/visitors/:username/totp", controllers.SiteAuthController.EnableTOTP)
				sitesGroup.DELETE("/:id/siteauth/visitors/:username", controllers.SiteAuthController.DeleteVisitor)
				sitesGroup.POST("/:id/siteauth/verify", controllers.SiteAuthController.Verify)

				// Independent Config Updates
				sitesGroup.PUT("/:id/prerender", controllers.SitesController.UpdateSitePrerenderConfig)
				sitesGroup.PUT("/:id/push", controllers.SitesController.UpdateSitePushConfig)
				sitesGroup.PUT("/:id/firewall", controllers.SitesController.UpdateSiteFirewallConfig)

				// 添加站点
				sitesGroup.POST("", controllers.SitesController.AddSite)

				// 更新站点
				sitesGroup.PUT("/:id", controllers.SitesController.UpdateSite)

				// 删除站点
				sitesGroup.DELETE("/:id", controllers.SitesController.DeleteSite)

				// 启动/停止站点服务器
				sitesGroup.POST("/:id/start", controllers.SitesController.StartSite)
				sitesGroup.POST("/:id/stop", controllers.SitesController.StopSite)

				// 静态资源管理 API
				// 获取站点的静态资源文件列表
				sitesGroup.GET("/:id/static", controllers.SitesController.GetStaticFiles)

				// 上传静态资源文件
				sitesGroup.POST("/:id/static", controllers.SitesController.UploadStaticFile)

				// 解压文件
				sitesGroup.POST("/:id/static/extract", controllers.SitesController.ExtractFile)

				// 删除静态资源文件
				sitesGroup.DELETE("/:id/static", controllers.SitesController.DeleteStaticFile)

				// 批量删除静态资源文件
				sitesGroup.POST("/:id/static/batch-delete", controllers.SitesController.BatchDeleteStaticFiles)

			}
		}
	}
}
