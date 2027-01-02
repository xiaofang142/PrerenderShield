package controllers

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"prerender-shield/internal/firewall/detectors"
)

// ExportFirewallRules 导出自定义规则 JSON（SL-09）
func (c *MonitoringController) ExportFirewallRules(ctx *gin.Context) {
	siteID := ctx.Query("site_id")
	if siteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	data, err := c.fwRulesRepo.Get(siteID)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to load rules"})
		return
	}
	if data == nil {
		data = map[string]interface{}{"rules": []interface{}{}}
	}
	body, _ := json.MarshalIndent(map[string]interface{}{
		"site_id": siteID, "version": 1, "rules": data["rules"],
	}, "", "  ")
	ctx.Header("Content-Disposition", "attachment; filename=firewall_rules_"+siteID+".json")
	ctx.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

// ImportFirewallRules 导入自定义规则 JSON（SL-09）：mode=replace（默认）| merge
func (c *MonitoringController) ImportFirewallRules(ctx *gin.Context) {
	var req struct {
		SiteID string                   `json:"site_id"`
		Mode   string                   `json:"mode"` // replace | merge
		Rules  []detectors.UICustomRule `json:"rules"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": err.Error()})
		return
	}
	if req.SiteID == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "site_id is required"})
		return
	}
	if len(req.Rules) == 0 {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "rules is required"})
		return
	}
	validFields := map[string]bool{"query": true, "path": true, "url": true, "header": true, "body": true, "ip": true, "user_agent": true, "cookie": true, "method": true, "ja4": true, "asn": true, "ip_group": true, "country": true}
	validOps := map[string]bool{"contains": true, "equals": true, "matches": true, "regex": true, "gt": true, "lt": true, "in": true, "prefix": true, "exists": true}
	validActions := map[string]bool{"allow": true, "block": true, "log": true, "challenge": true, "redirect": true}

	for i := range req.Rules {
		r := &req.Rules[i]
		if strings.TrimSpace(r.ID) == "" {
			r.ID = "rule-" + uuid.NewString()[:8]
		}
		if strings.TrimSpace(r.Name) == "" {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "rule name is required"})
			return
		}
		if r.Action == "" {
			r.Action = "block"
		}
		if !validActions[strings.ToLower(r.Action)] {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "invalid action: " + r.Action})
			return
		}
		conds := append([]detectors.UICondition{}, r.Conditions...)
		if r.Field != "" || r.Operator != "" {
			conds = append(conds, detectors.UICondition{Field: r.Field, Operator: r.Operator, Value: r.Value})
		}
		if len(conds) == 0 {
			ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "rule " + r.Name + " requires at least one condition"})
			return
		}
		for _, cond := range conds {
			if !validFields[strings.ToLower(cond.Field)] {
				ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "invalid field: " + cond.Field})
				return
			}
			if !validOps[strings.ToLower(cond.Operator)] {
				ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "invalid operator: " + cond.Operator})
				return
			}
			if (cond.Operator == "matches" || cond.Operator == "regex") && cond.Value != "" {
				if _, err := regexp.Compile(cond.Value); err != nil {
					ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "invalid regex in rule " + r.Name + ": " + err.Error()})
					return
				}
			}
		}
	}

	final := req.Rules
	if strings.ToLower(req.Mode) == "merge" {
		existing, _ := c.fwRulesRepo.Get(req.SiteID)
		var old []detectors.UICustomRule
		if existing != nil {
			if raw, err := json.Marshal(existing["rules"]); err == nil {
				_ = json.Unmarshal(raw, &old)
			}
		}
		idx := map[string]int{}
		for i, r := range old {
			idx[r.ID] = i
		}
		for _, r := range req.Rules {
			if i, ok := idx[r.ID]; ok {
				old[i] = r
			} else {
				idx[r.ID] = len(old)
				old = append(old, r)
			}
		}
		final = old
	}
	payload, _ := json.Marshal(gin.H{"rules": final})
	if err := c.fwRulesRepo.Save(req.SiteID, payload); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to save rules"})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "rules imported", "data": gin.H{"count": len(final)}})
}
