package middleware

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"

	"prerender-shield/internal/config"
	"prerender-shield/internal/firewall"
	"prerender-shield/internal/firewall/accesslist"
	"prerender-shield/internal/firewall/punish"
	"prerender-shield/internal/firewall/types"
	"prerender-shield/internal/logging"
	"prerender-shield/internal/models"
	pkgredis "prerender-shield/internal/redis"
	"prerender-shield/internal/repository"
	"prerender-shield/internal/services"
	"prerender-shield/internal/wafconf"
)

// wafLogObserver 仅供测试观察写入的 WAF 日志（生产为 nil）
var wafLogObserver func(models.AccessLog)

// newPunishStore 处罚存储工厂（测试可替换为内存实现；Redis 不可用时返回 nil 跳过处罚）
var newPunishStore = func(rc *pkgredis.Client) punish.Store {
	if rc == nil || rc.GetRawClient() == nil {
		return nil
	}
	return punish.NewRedisStore(rc.GetRawClient())
}

// resolvePunishPolicy 合并 YAML punishment 与 WAF Settings（wafRepo）中的处罚策略
func resolvePunishPolicy(site config.SiteConfig, wafRepo *repository.WafRepository) punish.Policy {
	pc := site.Firewall.Punishment
	p := punish.Policy{
		Enabled:   pc.Enabled,
		Threshold: pc.Threshold,
		Window:    time.Duration(pc.WindowSec) * time.Second,
		Ban:       time.Duration(pc.BanSeconds) * time.Second,
		Permanent: pc.Permanent,
	}
	if wafRepo != nil {
		if cfg, err := wafRepo.GetWafConfigBySiteID(site.ID); err == nil && cfg != nil &&
			(cfg.PunishEnabled || cfg.PunishThreshold > 0 || cfg.PunishWindowSec > 0 || cfg.PunishBanSeconds > 0 || cfg.PunishPermanent) {
			p = punish.Policy{
				Enabled:   cfg.PunishEnabled,
				Threshold: cfg.PunishThreshold,
				Window:    time.Duration(cfg.PunishWindowSec) * time.Second,
				Ban:       time.Duration(cfg.PunishBanSeconds) * time.Second,
				Permanent: cfg.PunishPermanent,
			}
		}
	}
	return p.Normalize()
}

// resolvedWafAction WAF 运行模式与命中动作解析结果
type resolvedWafAction struct {
	enabled         bool
	action          string // block | log | challenge | redirect
	message         string
	redirectURL     string
	redirectCode    int
	customBlockPage string
	wafCfg          *models.WafConfig
	ext             *wafconf.ExtConfig
}

// resolveWafAction 合并内存配置与 WAF Settings（wafRepo）配置：
//   - Enabled 以 wafRepo 为准（R12-BUG-2）
//   - Mode=observe 强制 action=log；否则 wafRepo.Action 优先，回退 site.Firewall.ActionConfig.DefaultAction
func resolveWafAction(site config.SiteConfig, wafRepo *repository.WafRepository) resolvedWafAction {
	ac := site.Firewall.ActionConfig
	ra := resolvedWafAction{
		enabled:      site.Firewall.Enabled,
		action:       strings.ToLower(strings.TrimSpace(ac.DefaultAction)),
		message:      ac.BlockMessage,
		redirectURL:  strings.TrimSpace(ac.RedirectURL),
		redirectCode: ac.RedirectCode,
	}
	if ac.ObserveMode {
		ra.action = "log"
	}

	if wafRepo != nil {
		if wafCfg, err := wafRepo.GetWafConfigBySiteID(site.ID); err == nil && wafCfg != nil {
			ra.enabled = wafCfg.Enabled
			observed := strings.EqualFold(strings.TrimSpace(wafCfg.Mode), "observe")
			if wafCfg.Action != "" && !observed {
				ra.action = strings.ToLower(strings.TrimSpace(wafCfg.Action))
			}
			if strings.EqualFold(strings.TrimSpace(wafCfg.Mode), "block") && ra.action == "log" && !ac.ObserveMode {
				// 显式切回阻断但未指定动作：恢复默认 block
				ra.action = "block"
			}
			if observed {
				ra.action = "log"
			}
			if strings.TrimSpace(wafCfg.RedirectURL) != "" {
				ra.redirectURL = strings.TrimSpace(wafCfg.RedirectURL)
			}
			ra.wafCfg = wafCfg
			ra.customBlockPage = wafCfg.CustomBlockPage
		}
	}
	ra.ext = resolveExtConfig(site, ra.wafCfg)

	if ra.message == "" {
		ra.message = "Request blocked by firewall"
	}
	switch ra.action {
	case "block", "log", "challenge", "redirect":
	default:
		ra.action = "block"
	}
	if ra.action == "redirect" && ra.redirectURL == "" {
		// 未配置跳转目标时回退阻断，避免把攻击者 302 到空地址
		ra.action = "block"
	}
	if ra.redirectCode != http.StatusMovedPermanently && ra.redirectCode != http.StatusFound && ra.redirectCode != http.StatusTemporaryRedirect {
		ra.redirectCode = http.StatusFound
	}
	return ra
}

// WafMiddleware implements the Web Application Firewall logic
func WafMiddleware(site config.SiteConfig, wafRepo *repository.WafRepository, redisClient *pkgredis.Client, geoIP services.GeoIPResolver, wafEngine *firewall.Engine, logWriter *WafLogWriter) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 门禁读取权威源（R12-BUG-2 修复）：WAF Settings UI（PUT /sites/:id/waf）保存到
		// wafRepo，而这里此前只读启动内存快照 site.Firewall.Enabled。改为每次请求实时读 repo；
		// 同时解析运行模式（block/observe）与命中动作（block/log/challenge/redirect）。
		ra := resolveWafAction(site, wafRepo)
		if !ra.enabled {
			c.Next()
			return
		}
		ext := ra.ext

		// challenge 动作：已通过挑战的客户端直接放行；math 模式先处理表单提交
		if ra.action == "challenge" {
			mode := challengeMode(ext)
			if verifyWafChallengeMode(c.Request, site.ID, mode, time.Now()) {
				c.Next()
				return
			}
			if mode == "math" && c.Request.Method == http.MethodPost {
				trySolveMathChallenge(c, site.ID, ext, time.Now())
				return
			}
		}

		clientIP := c.ClientIP()
		requestPath := c.Request.URL.Path
		userAgent := c.Request.UserAgent()
		method := c.Request.Method
		requestID := uuid.New().String()
		startTime := time.Now()

		// 处罚服务：Redis 可用时启用（Redis 故障降级跳过，不阻塞流量）
		ps := punish.NewService(newPunishStore(redisClient))
		var er *extRedis
		if redisClient != nil && redisClient.GetRawClient() != nil {
			rdb := redisClient.GetRawClient()
			ctx := redisClient.Context()
			er = &extRedis{incr: func(key string, window time.Duration) (int64, error) {
				return atomicIncrWithExpire(ctx, rdb, key, window)
			}}
		}

		// handle 按当前动作处理命中：actionOverride 非空时覆盖站点动作（自定义规则/语义观察等）
		handle := func(actionOverride, reason, ruleID string, _ *types.Threat) {
			action := ra.action
			if actionOverride != "" {
				action = actionOverride
			}
			statusCode := http.StatusForbidden
			if action == "log" {
				statusCode = http.StatusOK
			}
			// 供大屏采集中间件识别拦截事件与规则类型（观察模式仅记录不拦截）
			if action != "log" {
				c.Set(ContextKeyWafBlocked, true)
				c.Set(ContextKeyWafRuleID, ruleID)
				c.Set(ContextKeyWafReason, reason)
			}

			log := models.AccessLog{
				ID:          uuid.New().String(),
				SiteID:      site.ID,
				RequestID:   requestID,
				IPAddress:   clientIP,
				Method:      method,
				RequestPath: requestPath,
				UserAgent:   userAgent,
				StatusCode:  statusCode,
				Action:      action,
				RuleID:      ruleID,
				Reason:      reason,
				CreatedAt:   time.Now(),
			}
			if wafLogObserver != nil {
				wafLogObserver(log)
			}
			// Syslog 外推（SL-76）：未配置时零开销返回
			logging.SendAccessLogSyslog(log)

			// 异步批量写入日志
			if logWriter != nil {
				logWriter.Write(log)
			} else if wafRepo != nil {
				wafRepo.CreateAccessLog(&log)
			}

			duration := time.Since(startTime).Milliseconds()

			// 自动处罚：阻断/重定向类命中累计计数，达到阈值后写入限时/永久封禁
			if ps != nil && (action == "block" || action == "redirect") {
				pp := resolvePunishPolicy(site, wafRepo)
				if triggered, rec := ps.OnHit(site.ID, clientIP, pp, reason, time.Now()); triggered && rec != nil {
					logging.DefaultLogger.Info("[WAF Punish] %s banned after %d hits in %s (permanent=%v, reason=%s)\n",
						clientIP, rec.Strikes, pp.Window, rec.Permanent, reason)
				}
			}

			switch action {
			case "log":
				// 观察模式 / 仅记录：不拦截，继续放行
				logging.DefaultLogger.Info("[WAF Observe] [%dms] %s %s from %s - %s (Rule: %s)\n",
					duration, method, requestPath, clientIP, reason, ruleID)
				c.Next()
			case "redirect":
				c.Redirect(ra.redirectCode, ra.redirectURL)
				c.Abort()
				logging.DefaultLogger.Info("[WAF Redirect] [%dms] %s %s from %s - %s (Rule: %s) -> %s\n",
					duration, method, requestPath, clientIP, reason, ruleID, ra.redirectURL)
			case "challenge":
				serveWafChallengeExt(c, site.ID, requestID, ext, time.Now())
				c.Abort()
				logging.DefaultLogger.Info("[WAF Challenge] [%dms] %s %s from %s - %s (Rule: %s)\n",
					duration, method, requestPath, clientIP, reason, ruleID)
			default: // block
				renderBlockResponse(c, &ra, reason, requestID)
				c.Abort()
				logging.DefaultLogger.Info("[WAF Blocked] [%dms] %s %s from %s - %s (Rule: %s)\n",
					duration, method, requestPath, clientIP, reason, ruleID)
			}
		}

		info := buildRequestInfo(c.Request, site, ext, clientIP, geoIP)

		// 1. Whitelist Check - 白名单直接放行（支持 IP/CIDR/URL/JA4/ASN/国家/IP 组）
		wlEntries := append([]string{}, site.Firewall.Whitelist...)
		if ext != nil && ext.Access != nil {
			wlEntries = append(wlEntries, extAccessEntries(ext.Access.Whitelist)...)
		}
		if ok, _ := accesslist.MatchList(wlEntries, info); ok {
			c.Next()
			return
		}

		// 1.2 请求防重放（SL-23）
		if ext != nil {
			if msg := checkReplayGuard(c.Request, ext.Replay, site.ID, time.Now()); msg != "" {
				handle("", "replay guard: "+msg, "replay_guard", nil)
				return
			}
		}

		// 1.5 IP 处罚检查：已处于限时/永久封禁的 IP 直接阻断（到期记录惰性自动解封）
		if ps != nil {
			if rec, banned := ps.Get(site.ID, clientIP, time.Now()); banned && rec != nil {
				limit := "永久"
				if !rec.Permanent {
					limit = fmt.Sprintf("剩余 %ds", rec.RemainingSeconds(time.Now()))
				}
				log := models.AccessLog{
					ID:          uuid.New().String(),
					SiteID:      site.ID,
					RequestID:   requestID,
					IPAddress:   clientIP,
					Method:      method,
					RequestPath: requestPath,
					UserAgent:   userAgent,
					StatusCode:  http.StatusForbidden,
					Action:      "block",
					RuleID:      "ip_punish",
					Reason:      fmt.Sprintf("IP is banned (%s): %s", limit, rec.Reason),
					CreatedAt:   time.Now(),
				}
				if wafLogObserver != nil {
					wafLogObserver(log)
				}
				if logWriter != nil {
					logWriter.Write(log)
				} else if wafRepo != nil {
					wafRepo.CreateAccessLog(&log)
				}
				logging.DefaultLogger.Info("[WAF Punish] [%dms] %s %s from %s - banned (%s)\n",
					time.Since(startTime).Milliseconds(), method, requestPath, clientIP, limit)
				c.JSON(http.StatusForbidden, gin.H{
					"code":       403,
					"message":    "IP is temporarily blocked by WAF punishment policy",
					"reason":     log.Reason,
					"request_id": requestID,
				})
				c.Abort()
				return
			}
		}
		if memBans.active(site.ID+"|"+clientIP, time.Now()) {
			handle("", "IP temporarily blocked due to high error rate", "error_rate_limit", nil)
			return
		}

		// 1.6 恶意 JA4 指纹情报（SL-28）
		if ja4Blacklisted(info.JA4, ext) {
			handle("", "malicious JA4 fingerprint: "+info.JA4, "ja4_blacklist", nil)
			return
		}

		// 2. Blacklist Check - 多维黑名单直接阻断（兼容原有 IP 列表 + Ext 条目）
		blEntries := append([]string{}, site.Firewall.Blacklist...)
		if ext != nil && ext.Access != nil {
			blEntries = append(blEntries, extAccessEntries(ext.Access.Blacklist)...)
		}
		if ok, matched := accesslist.MatchList(blEntries, info); ok {
			_ = matched
			handle("", "IP is in blacklist", "ip_blacklist", nil)
			return
		}

		// 3. GeoIP Check - 地理位置检查
		if site.Firewall.GeoIPConfig.Enabled && geoIP != nil {
			countryCode, err := geoIP.LookupCountryISO(clientIP)
			if err == nil && countryCode != "" {
				// Check BlockList
				for _, blockedCode := range site.Firewall.GeoIPConfig.BlockList {
					if blockedCode == countryCode {
						handle("", "Country is blocked: "+countryCode, "geoip_block", nil)
						return
					}
				}

				// Check AllowList (only if configured)
				if len(site.Firewall.GeoIPConfig.AllowList) > 0 {
					allowed := false
					for _, allowedCode := range site.Firewall.GeoIPConfig.AllowList {
						if allowedCode == countryCode {
							allowed = true
							break
						}
					}
					if !allowed {
						handle("", "Country not in allow list: "+countryCode, "geoip_allow", nil)
						return
					}
				}
			}
		}

		// 4. Path Traversal Detection - 路径遍历检测
		if isPathTraversal(requestPath) || isPathTraversal(userAgent) {
			handle("", "Path traversal detected", "path_traversal", nil)
			return
		}

		// 4.5 高级限频（SL-16）
		if ext != nil && len(ext.RateLimits) > 0 {
			var incr func(string, time.Duration) int64
			if er != nil {
				incr = func(key string, window time.Duration) int64 {
					if n, err := er.incr(key, window); err == nil {
						return n
					}
					return advRateMem.incr(key, window)
				}
			}
			if blocked, rule := evalAdvancedRateLimit(c.Request, site.ID, ext, clientIP, incr); blocked {
				handle("", "Advanced rate limit exceeded: "+rule, "rate_limit_advanced", nil)
				return
			}
		}

		// 5. Rate Limiting - 频率限制（原子操作，使用 Lua 脚本避免竞态）
		if site.Firewall.RateLimitConfig.Enabled && redisClient != nil {
			limit := site.Firewall.RateLimitConfig.Requests
			window := site.Firewall.RateLimitConfig.Window

			key := fmt.Sprintf("ratelimit:%s:%s", site.ID, clientIP)
			rdb := redisClient.GetRawClient()
			ctx := redisClient.Context()

			count, err := atomicIncrWithExpire(ctx, rdb, key, time.Duration(window)*time.Second)
			if err == nil && int(count) > limit {
				handle("", "Rate limit exceeded", "rate_limit", nil)
				return
			}
		}

		// 6. OWASP Content Detection - 内容威胁检测
		// R12-BUG-5 修复②：渲染引擎的回环导航（内部标记）跳过 WAF，
		// 避免渲染器抓自家页面被自家拦截产生 403 渲染产物。
		if wafEngine != nil && c.GetHeader("X-Prerender-Internal") == "" {
			result, err := wafEngine.CheckRequest(c.Request)
			if err == nil && result != nil && !result.Allow {
				semEnabled, semObserve := semanticPolicy(ext)
				minSev := detectionMinSeverity(ext)
				for _, t := range result.Threats {
					if strings.HasPrefix(t.RuleID, "semantic-") {
						if !semEnabled {
							continue
						}
						if semObserve {
							handle("log", fmt.Sprintf("OWASP threat: %s - %s", t.Type, t.Message), t.RuleID, &t)
							return
						}
						handle("", fmt.Sprintf("OWASP threat: %s - %s", t.Type, t.Message), t.RuleID, &t)
						return
					}
					// 自定义规则动作覆盖（SL-08）：challenge / redirect 按规则动作执行
					if t.Type == "custom_rule" && (t.SubType == "challenge" || t.SubType == "redirect") {
						condOK := true
						if t.SubType == "challenge" {
							condOK = shouldChallenge(c.Request, site.ID, ext, clientIP)
						}
						if condOK {
							handle(t.SubType, fmt.Sprintf("OWASP threat: %s - %s", t.Type, t.Message), t.RuleID, &t)
						} else {
							handle("block", fmt.Sprintf("OWASP threat: %s - %s", t.Type, t.Message), t.RuleID, &t)
						}
						return
					}
					if !threatMeetsSeverity(t.Severity, minSev) {
						continue
					}
					condOK := true
					if ra.action == "challenge" {
						condOK = shouldChallenge(c.Request, site.ID, ext, clientIP)
					}
					if condOK {
						handle("", fmt.Sprintf("OWASP threat: %s - %s", t.Type, t.Message), t.RuleID, &t)
					} else {
						handle("block", fmt.Sprintf("OWASP threat: %s - %s", t.Type, t.Message), t.RuleID, &t)
					}
					return
				}
			}
		}

		// 7. 通过所有检查，放行并记录错误响应（SL-18 高频错误限制）
		c.Next()
		if ext != nil && ext.ErrorRate != nil && ext.ErrorRate.Enabled {
			if errorLimitHit(c.Request, site.ID, clientIP, c.Writer.Status(), ext.ErrorRate, er, ps, time.Now()) {
				logging.DefaultLogger.Info("[WAF ErrorLimit] %s hit error-rate threshold (status=%d)\n", clientIP, c.Writer.Status())
			}
		}
	}
}

// pathTraversalPatterns 路径遍历检测正则
var pathTraversalPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\.\./|\.\.\\`),
	regexp.MustCompile(`%2e%2e%2f|%2e%2e/|%2e%2e%5c`),
	regexp.MustCompile(`\.\.%2f|\.\.%5c`),
	regexp.MustCompile(`%252e%252e`),
	regexp.MustCompile(`\.\./\.\./`),
}

// sensitivePatterns 敏感文件路径
var sensitivePatterns = []string{
	"/etc/passwd", "/etc/shadow", "/etc/hosts",
	"/proc/self", "/proc/version",
	"web.config", ".env", ".git/",
	"/win.ini", "/winnt/system32",
}

// atomicIncrWithExpire 使用 Lua 脚本原子性地执行 INCR + EXPIRE，避免竞态条件
var rateLimitScript = redis.NewScript(`
local current = redis.call('INCR', KEYS[1])
if current == 1 then
    redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return current
`)

func atomicIncrWithExpire(ctx context.Context, rdb *redis.Client, key string, ttl time.Duration) (int64, error) {
	result, err := rateLimitScript.Run(ctx, rdb, []string{key}, int(ttl.Seconds())).Int64()
	return result, err
}

// isPathTraversal 检测路径遍历攻击
func isPathTraversal(path string) bool {
	if path == "" {
		return false
	}
	lower := strings.ToLower(path)
	for _, re := range pathTraversalPatterns {
		if re.MatchString(lower) {
			return true
		}
	}
	for _, sensitive := range sensitivePatterns {
		if strings.Contains(lower, sensitive) {
			return true
		}
	}
	return false
}
