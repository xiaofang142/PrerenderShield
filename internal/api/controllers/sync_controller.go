package controllers

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/config"
)

// SyncController 主从配置同步（SL-63）：导出/导入带版本校验的配置快照。
// 多实例共享同一 Redis 部署时，从节点导入同一快照即可保持站点/全局配置一致；
// 导入后由 ConfigManager 持久化并广播给监听者（站点处理器按需重建）。
type SyncController struct {
	cm *config.ConfigManager
}

func NewSyncController(cm *config.ConfigManager) *SyncController {
	return &SyncController{cm: cm}
}

type configSnapshot struct {
	Version    string         `json:"version"`
	ExportedAt string         `json:"exported_at"`
	Config     *config.Config `json:"config"`
}

func snapshotVersion(cfg *config.Config) string {
	b, _ := json.Marshal(cfg)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ExportConfig 导出配置快照
func (c *SyncController) ExportConfig(ctx *gin.Context) {
	if c.cm == nil {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "config manager unavailable"})
		return
	}
	cfg := c.cm.GetConfig()
	snap := configSnapshot{Version: snapshotVersion(cfg), ExportedAt: time.Now().UTC().Format(time.RFC3339), Config: cfg}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": snap})
}

// ImportConfig 导入配置快照：body 为 ExportConfig 的 data（或直接 {version, config}）
func (c *SyncController) ImportConfig(ctx *gin.Context) {
	if c.cm == nil {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "config manager unavailable"})
		return
	}
	var req struct {
		Version          string         `json:"version"`
		Config           *config.Config `json:"config"`
		SkipVersionCheck bool           `json:"skip_version_check"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if req.Config == nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "config is required"})
		return
	}
	want := snapshotVersion(req.Config)
	if !req.SkipVersionCheck && req.Version != "" && req.Version != want {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "config version mismatch (payload corrupted?)"})
		return
	}
	if err := c.cm.Mutate(func(cur *config.Config) (*config.Config, error) {
		return req.Config, nil
	}); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "config imported", "data": gin.H{"version": want}})
}

// ConfigVersion 返回当前配置版本（用于主从比对）
func (c *SyncController) ConfigVersion(ctx *gin.Context) {
	if c.cm == nil {
		ctx.JSON(http.StatusServiceUnavailable, gin.H{"code": 503, "message": "config manager unavailable"})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{"version": snapshotVersion(c.cm.GetConfig())}})
}
