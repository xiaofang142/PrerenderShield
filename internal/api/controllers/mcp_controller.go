package controllers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"

	"prerender-shield/internal/config"
	"prerender-shield/internal/firewall/punish"
)

// MCPController 以 JSON-RPC 2.0 暴露管理能力（SL-87）：
// 支持 initialize / ping / tools/list / tools/call，工具覆盖站点、概览、封禁管理。
type MCPController struct {
	cm      *config.ConfigManager
	wafRepo accessLogReader
	redis   *redis.Client
}

func NewMCPController(cm *config.ConfigManager, wafRepo accessLogReader, rawRedis *redis.Client) *MCPController {
	return &MCPController{cm: cm, wafRepo: wafRepo, redis: rawRedis}
}

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func mcpResult(id interface{}, result interface{}) gin.H {
	return gin.H{"jsonrpc": "2.0", "id": id, "result": result}
}

func mcpErr(id interface{}, code int, msg string) gin.H {
	return gin.H{"jsonrpc": "2.0", "id": id, "error": mcpError{Code: code, Message: msg}}
}

func mcpTools() []map[string]interface{} {
	return []map[string]interface{}{
		{"name": "list_sites", "description": "List configured sites", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
		{"name": "waf_overview", "description": "Summarize requests and blocked counts from access logs", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"site_id": map[string]interface{}{"type": "string"}}}},
		{"name": "list_punishments", "description": "List active IP punishments", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"site_id": map[string]interface{}{"type": "string"}}, "required": []string{"site_id"}}},
		{"name": "ban_ip", "description": "Ban an IP temporarily or permanently", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"site_id": map[string]interface{}{"type": "string"}, "ip": map[string]interface{}{"type": "string"}, "permanent": map[string]interface{}{"type": "boolean"}, "seconds": map[string]interface{}{"type": "number"}, "reason": map[string]interface{}{"type": "string"}}, "required": []string{"site_id", "ip"}}},
		{"name": "unban_ip", "description": "Remove an IP punishment", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"site_id": map[string]interface{}{"type": "string"}, "ip": map[string]interface{}{"type": "string"}}, "required": []string{"site_id", "ip"}}},
	}
}

func (c *MCPController) punishService() *punish.Service {
	if c.redis == nil {
		return nil
	}
	return punish.NewService(punish.NewRedisStore(c.redis))
}

func (c *MCPController) callTool(name string, args map[string]interface{}) (interface{}, error) {
	str := func(k string) string {
		if v, ok := args[k]; ok {
			if s, ok := v.(string); ok {
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	switch name {
	case "list_sites":
		if c.cm == nil {
			return []interface{}{}, nil
		}
		out := []map[string]interface{}{}
		for _, s := range c.cm.GetConfig().Sites {
			out = append(out, map[string]interface{}{"id": s.ID, "name": s.Name, "domains": s.Domains, "port": s.Port, "mode": s.Mode})
		}
		return out, nil
	case "waf_overview":
		siteID := str("site_id")
		var logs []struct{ action string }
		_ = logs
		total, blocked := 0, 0
		if c.wafRepo != nil {
			if siteID == "" && c.cm != nil {
				for _, s := range c.cm.GetConfig().Sites {
					ls, _, err := c.wafRepo.GetAccessLogs(s.ID, 1, 1000)
					if err == nil {
						total += len(ls)
						for _, l := range ls {
							if l.Action == "block" || l.Action == "challenge" || l.Action == "redirect" {
								blocked++
							}
						}
					}
				}
			} else if siteID != "" {
				ls, _, err := c.wafRepo.GetAccessLogs(siteID, 1, 1000)
				if err == nil {
					total = len(ls)
					for _, l := range ls {
						if l.Action == "block" || l.Action == "challenge" || l.Action == "redirect" {
							blocked++
						}
					}
				}
			}
		}
		return map[string]interface{}{"requests": total, "blocked": blocked}, nil
	case "list_punishments":
		svc := c.punishService()
		if svc == nil {
			return nil, fmt.Errorf("punishment store unavailable")
		}
		recs := svc.List(str("site_id"), time.Now())
		out := make([]map[string]interface{}, 0, len(recs))
		for _, r := range recs {
			out = append(out, map[string]interface{}{"ip": r.IP, "permanent": r.Permanent, "remaining_seconds": r.RemainingSeconds(time.Now()), "reason": r.Reason})
		}
		return out, nil
	case "ban_ip":
		svc := c.punishService()
		if svc == nil {
			return nil, fmt.Errorf("punishment store unavailable")
		}
		siteID, ip := str("site_id"), str("ip")
		if siteID == "" || ip == "" {
			return nil, fmt.Errorf("site_id and ip are required")
		}
		permanent, _ := args["permanent"].(bool)
		seconds := 600
		if v, ok := args["seconds"].(float64); ok && v > 0 {
			seconds = int(v)
		}
		reason := str("reason")
		if reason == "" {
			reason = "mcp ban"
		}
		if err := svc.Ban(siteID, ip, permanent, seconds, reason, time.Now()); err != nil {
			return nil, err
		}
		return map[string]interface{}{"banned": true, "ip": ip, "permanent": permanent}, nil
	case "unban_ip":
		svc := c.punishService()
		if svc == nil {
			return nil, fmt.Errorf("punishment store unavailable")
		}
		if err := svc.Unban(str("site_id"), str("ip")); err != nil {
			return nil, err
		}
		return map[string]interface{}{"unbanned": true}, nil
	default:
		return nil, fmt.Errorf("unknown tool: %s", name)
	}
}

// Handle POST /api/v1/mcp
func (c *MCPController) Handle(ctx *gin.Context) {
	var req mcpRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, mcpErr(nil, -32700, "parse error: "+err.Error()))
		return
	}
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		ctx.JSON(http.StatusBadRequest, mcpErr(req.ID, -32600, "invalid jsonrpc version"))
		return
	}
	switch req.Method {
	case "initialize":
		ctx.JSON(http.StatusOK, mcpResult(req.ID, map[string]interface{}{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]interface{}{"tools": map[string]interface{}{}},
			"serverInfo":      map[string]interface{}{"name": "prerender-shield", "version": "3.3.0"},
		}))
	case "notifications/initialized", "ping":
		ctx.JSON(http.StatusOK, mcpResult(req.ID, map[string]interface{}{}))
	case "tools/list":
		ctx.JSON(http.StatusOK, mcpResult(req.ID, map[string]interface{}{"tools": mcpTools()}))
	case "tools/call":
		var params struct {
			Name      string                 `json:"name"`
			Arguments map[string]interface{} `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			ctx.JSON(http.StatusOK, mcpErr(req.ID, -32602, "invalid params"))
			return
		}
		out, err := c.callTool(params.Name, params.Arguments)
		if err != nil {
			ctx.JSON(http.StatusOK, mcpResult(req.ID, map[string]interface{}{
				"isError": true,
				"content": []map[string]interface{}{{"type": "text", "text": err.Error()}},
			}))
			return
		}
		b, _ := json.Marshal(out)
		ctx.JSON(http.StatusOK, mcpResult(req.ID, map[string]interface{}{
			"content": []map[string]interface{}{{"type": "text", "text": string(b)}},
		}))
	default:
		ctx.JSON(http.StatusOK, mcpErr(req.ID, -32601, "method not found"))
	}
}
