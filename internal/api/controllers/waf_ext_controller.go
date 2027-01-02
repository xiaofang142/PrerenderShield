package controllers

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"prerender-shield/internal/firewall/accesslist"
	"prerender-shield/internal/firewall/rulepack"
	"prerender-shield/internal/models"
	"prerender-shield/internal/outbound"
)

var (
	fallbackRulepackStore = rulepack.NewMemoryStore()
	fallbackIPGroupStore  = accesslist.NewMemoryStore()
)

// rulepackAdapter 把 *redis.Client 适配为 rulepack.Store（string 签名）
type rpRedisClient struct{ raw *redis.Client }

func (r *rpRedisClient) Get(key string) (string, error) {
	return r.raw.Get(r.raw.Context(), key).Result()
}

func (r *rpRedisClient) Set(key, value string, ttl time.Duration) error {
	return r.raw.Set(r.raw.Context(), key, value, ttl).Err()
}

func (c *FirewallController) rulepackStore() rulepack.Store {
	if c.deps == nil || c.deps.RedisClient == nil || c.deps.RedisClient.GetRawClient() == nil {
		return fallbackRulepackStore
	}
	return rulepack.NewRedisStore(&rpRedisClient{raw: c.deps.RedisClient.GetRawClient()})
}

// GetRulePack 返回站点当前规则包与内置加强包信息（SL-04/05）
func (c *FirewallController) GetRulePack(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	store := c.rulepackStore()
	cur, _ := store.Load(siteID)
	builtin := rulepack.BuiltinStrict()
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{
		"site_id": siteID,
		"pack":    cur,
		"builtin": builtin,
	}})
}

// SaveRulePack 导入/覆盖规则包：PUT body {site_id, pack}
func (c *FirewallController) SaveRulePack(ctx *gin.Context) {
	var req struct {
		SiteID string         `json:"site_id"`
		Pack   *rulepack.Pack `json:"pack"`
		Secret string         `json:"secret"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if req.SiteID == "" || req.Pack == nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id and pack are required"})
		return
	}
	if req.Secret != "" && !req.Pack.VerifySignature(req.Secret) {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "rulepack signature verification failed"})
		return
	}
	if err := req.Pack.Normalize(); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if err := c.rulepackStore().Save(req.SiteID, req.Pack); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "rulepack saved", "data": req.Pack})
}

// UpdateRulePack 在线更新（url）或离线导入（pack）二选一（SL-05）
func (c *FirewallController) UpdateRulePack(ctx *gin.Context) {
	var req struct {
		SiteID string         `json:"site_id"`
		URL    string         `json:"url"`
		Secret string         `json:"secret"`
		Pack   *rulepack.Pack `json:"pack"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if req.SiteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	var pack *rulepack.Pack
	var err error
	if req.Pack != nil {
		pack = req.Pack
		if req.Secret != "" && !pack.VerifySignature(req.Secret) {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "rulepack signature verification failed"})
			return
		}
		if err = pack.Normalize(); err != nil {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
			return
		}
	} else {
		if strings.TrimSpace(req.URL) == "" {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "url or pack is required"})
			return
		}
		pack, err = rulepack.FetchFromURL(outbound.Client(10*time.Second), req.URL, req.Secret)
		if err != nil {
			ctx.JSON(http.StatusBadGateway, gin.H{"code": 502, "message": "rulepack update failed: " + err.Error()})
			return
		}
	}
	if err := c.rulepackStore().Save(req.SiteID, pack); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "rulepack updated", "data": pack})
}

// DeleteRulePack 清除站点规则包（回退到内置规则）
func (c *FirewallController) DeleteRulePack(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	empty := &rulepack.Pack{Name: "empty", Version: "0", Rules: nil}
	if err := c.rulepackStore().Save(siteID, empty); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "rulepack cleared"})
}

func (c *FirewallController) ipGroupStore() accesslist.Store {
	if c.deps == nil || c.deps.RedisClient == nil || c.deps.RedisClient.GetRawClient() == nil {
		return fallbackIPGroupStore
	}
	return accesslist.NewRedisStore(c.deps.RedisClient.GetRawClient())
}

// GetIPGroups 列出站点 IP 组与内置组（SL-44）
func (c *FirewallController) GetIPGroups(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	groups, _ := c.ipGroupStore().List(siteID)
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{
		"groups":  groups,
		"builtin": accesslist.BuiltinGroups(),
	}})
}

// SaveIPGroups 覆盖保存站点 IP 组（SL-44）
func (c *FirewallController) SaveIPGroups(ctx *gin.Context) {
	var req struct {
		SiteID string             `json:"site_id"`
		Groups []accesslist.Group `json:"groups"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if req.SiteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	for i := range req.Groups {
		req.Groups[i].Name = strings.TrimSpace(req.Groups[i].Name)
		if req.Groups[i].Name == "" {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "group name is required"})
			return
		}
		if len(req.Groups[i].Entries) == 0 {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "group entries are required"})
			return
		}
	}
	if err := c.ipGroupStore().Save(req.SiteID, req.Groups); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "ip groups saved", "data": req.Groups})
}

// GetBlacklistLogs 黑白名单日志与今日命中（SL-45）
func (c *FirewallController) GetBlacklistLogs(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	page, _ := strconv.Atoi(ctx.DefaultQuery("page", "1"))
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "100"))
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 1000 {
		limit = 100
	}
	logs, _, err := c.wafRepo.GetAccessLogs(siteID, page, limit)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to fetch logs"})
		return
	}
	today := time.Now().Truncate(24 * time.Hour)
	items := make([]models.AccessLog, 0, len(logs))
	todayHits := 0
	for _, l := range logs {
		if !isACLRule(l.RuleID) {
			continue
		}
		items = append(items, l)
		if l.CreatedAt.After(today) {
			todayHits++
		}
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{
		"items": items, "total": len(items), "today_hits": todayHits,
	}})
}

func isACLRule(ruleID string) bool {
	switch ruleID {
	case "ip_blacklist", "ip_punish", "ja4_blacklist", "accesslist", "geoip_block", "geoip_allow", "threat_intel":
		return true
	}
	return false
}
