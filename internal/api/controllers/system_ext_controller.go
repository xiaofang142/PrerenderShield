package controllers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/outbound"
)

const outboundProxyKey = "system:outbound_proxy"

// GetOutboundProxy 查看当前出站代理（SL-91）
func (c *SystemController) GetOutboundProxy(ctx *gin.Context) {
	current := outbound.ProxyURL()
	if c.redisClient != nil {
		if v, err := c.redisClient.Get(outboundProxyKey); err == nil && strings.TrimSpace(v) != "" {
			current = v
		}
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": gin.H{"proxy_url": current}})
}

// UpdateOutboundProxy 设置出站 HTTP(S) 代理（空字符串=直连）（SL-91）
func (c *SystemController) UpdateOutboundProxy(ctx *gin.Context) {
	var req struct {
		ProxyURL string `json:"proxy_url"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	req.ProxyURL = strings.TrimSpace(req.ProxyURL)
	if req.ProxyURL != "" && !strings.HasPrefix(req.ProxyURL, "http://") && !strings.HasPrefix(req.ProxyURL, "https://") && !strings.HasPrefix(req.ProxyURL, "socks5://") {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "proxy_url must start with http://, https:// or socks5://"})
		return
	}
	if err := outbound.Configure(req.ProxyURL); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if c.redisClient != nil {
		_ = c.redisClient.Set(outboundProxyKey, req.ProxyURL, 0)
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "outbound proxy updated", "data": gin.H{"proxy_url": req.ProxyURL}})
}
