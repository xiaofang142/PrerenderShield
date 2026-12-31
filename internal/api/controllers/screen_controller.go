package controllers

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"prerender-shield/internal/config"
	"prerender-shield/internal/redis"
	"prerender-shield/internal/screen"
)

// ScreenController WAF 大屏控制器：浅色流量监控看板 + 深色态势大屏 + 实时指标
type ScreenController struct {
	svc *screen.Service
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
