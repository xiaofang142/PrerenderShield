package controllers

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"prerender-shield/internal/config"
	"prerender-shield/internal/models"
	"prerender-shield/internal/redis"
	"prerender-shield/internal/screen"
)

// ScreenController WAF 大屏控制器：浅色流量监控看板 + 深色态势大屏 + 实时指标
type ScreenController struct {
	svc       *screen.Service
	logSource func(siteID string, limit int) []models.AccessLog
}

// SetLogSource 注入访问日志来源（供维度统计与事件流使用，SL-70/72）
func (c *ScreenController) SetLogSource(fn func(siteID string, limit int) []models.AccessLog) {
	c.logSource = fn
}

// NewScreenController 创建大屏控制器
func NewScreenController(cfgFunc func() *config.Config, redisClient *redis.Client, visits screen.VisitStatsProvider) *ScreenController {
	if redisClient == nil {
		return &ScreenController{svc: screen.NewService(nil, cfgFunc, visits)}
	}
	return &ScreenController{svc: screen.NewService(redisClient.GetRawClient(), cfgFunc, visits)}
}

// NewScreenControllerWithService 使用自定义服务（测试用）
func NewScreenControllerWithService(svc *screen.Service) *ScreenController {
	return &ScreenController{svc: svc}
}

// GetOverview 获取浅色 WAF 流量看板数据
// GET /api/v1/waf/screen/overview?range=today|yesterday|custom&start=&end=
func (c *ScreenController) GetOverview(ctx *gin.Context) {
	rangeKey := ctx.Query("range")
	start := ctx.Query("start")
	end := ctx.Query("end")
	data, err := c.svc.Overview(rangeKey, start, end)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": data})
}

// GetBigScreen 获取深色 WAF 态势大屏数据
// GET /api/v1/waf/screen/bigscreen
func (c *ScreenController) GetBigScreen(ctx *gin.Context) {
	data, err := c.svc.BigScreen()
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": data})
}

// GetRealtime 获取轻量实时 QPS / 带宽快照
// GET /api/v1/waf/screen/realtime
func (c *ScreenController) GetRealtime(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": c.svc.Realtime()})
}

// GetDimensions 高级流量统计维度（SL-70）：浏览器/OS/设备/热门路径/状态码分布
// GET /api/v1/waf/screen/dimensions?site_id=&limit=
func (c *ScreenController) GetDimensions(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "500"))
	if limit <= 0 || limit > 5000 {
		limit = 500
	}
	var logs []models.AccessLog
	if c.logSource != nil {
		logs = c.logSource(siteID, limit)
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": screen.ComputeDimensions(logs)})
}

// GetEvents 实时安全事件流（SL-72）
// GET /api/v1/waf/screen/events?site_id=&limit=
func (c *ScreenController) GetEvents(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "50"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	var logs []models.AccessLog
	if c.logSource != nil {
		logs = c.logSource(siteID, 1000)
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{"items": screen.BuildEvents(logs, limit)}})
}
