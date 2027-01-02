package controllers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/config"
	"prerender-shield/internal/models"
	"prerender-shield/internal/report"
)

// ReportController 防护报告与周报/月报（SL-73 / SL-74）
type ReportController struct {
	cm      *config.ConfigManager
	wafRepo accessLogReader
}

// accessLogReader 日志读取接口（*repository.WafRepository 与内存仓储均满足）
type accessLogReader interface {
	GetAccessLogs(siteID string, page, limit int) ([]models.AccessLog, int64, error)
}

func NewReportController(cm *config.ConfigManager, wafRepo accessLogReader) *ReportController {
	return &ReportController{cm: cm, wafRepo: wafRepo}
}

// Types 报告类型列表
func (c *ReportController) Types(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": report.Types()})
}

func (c *ReportController) fetchLogs(siteID string) []models.AccessLog {
	if c.wafRepo == nil {
		return nil
	}
	logs, _, err := c.wafRepo.GetAccessLogs(siteID, 1, 1000)
	if err != nil {
		return nil
	}
	return logs
}

// Generate 生成报告：GET /reports?site_id=&type=overview|site|attack_logs|node&format=json|html&limit=
func (c *ReportController) Generate(ctx *gin.Context) {
	typ := ctx.DefaultQuery("type", "overview")
	if !report.ValidType(typ) {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "invalid report type"})
		return
	}
	siteID := ctx.Query("site_id")
	if siteID == "" && c.cm != nil {
		// 未指定站点：聚合全部站点日志
		sites := c.cm.GetConfig().Sites
		var logs []models.AccessLog
		for _, s := range sites {
			logs = append(logs, c.fetchLogs(s.ID)...)
		}
		limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "1000"))
		if limit > 0 && len(logs) > limit {
			logs = logs[:limit]
		}
		rep := report.Generate(typ, "", logs, timeNow())
		c.writeReport(ctx, rep)
		return
	}
	logs := c.fetchLogs(siteID)
	limit, _ := strconv.Atoi(ctx.DefaultQuery("limit", "1000"))
	if limit > 0 && len(logs) > limit {
		logs = logs[:limit]
	}
	rep := report.Generate(typ, siteID, logs, timeNow())
	c.writeReport(ctx, rep)
}

// Periodic 生成指定周期（weekly / monthly）报告：GET /reports/periodic?period=weekly&site_id=&format=html
func (c *ReportController) Periodic(ctx *gin.Context) {
	period := ctx.DefaultQuery("period", "weekly")
	start, end, ok := report.PeriodWindow(period, timeNow())
	if !ok {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "period must be weekly or monthly"})
		return
	}
	siteID := ctx.Query("site_id")
	var logs []models.AccessLog
	if siteID != "" {
		logs = c.fetchLogs(siteID)
	} else if c.cm != nil {
		for _, s := range c.cm.GetConfig().Sites {
			logs = append(logs, c.fetchLogs(s.ID)...)
		}
	}
	logs = report.FilterLogs(logs, start, end)
	rep := report.Generate("overview", siteID, logs, timeNow())
	rep.Period = period
	if period == "weekly" {
		rep.Title = "WAF 周报"
	} else {
		rep.Title = "WAF 月报"
	}
	rep.Sections = append([]report.Section{{
		Title: "周期",
		Rows:  [][2]string{{"统计窗口", start.Format("2006-01-02") + " ~ " + end.Format("2006-01-02")}},
	}}, rep.Sections...)
	c.writeReport(ctx, rep)
}

func (c *ReportController) writeReport(ctx *gin.Context, rep report.Report) {
	if ctx.Query("format") == "html" {
		ctx.Header("Content-Type", "text/html; charset=utf-8")
		ctx.String(http.StatusOK, report.RenderHTML(rep))
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": rep})
}

func timeNow() time.Time { return time.Now() }
