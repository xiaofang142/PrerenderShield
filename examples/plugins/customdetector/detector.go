// Package customdetector 是 Prerender Shield WAF 插件扩展点的最小示例：
// 实现 firewall.CoreDetector 接口，通过 Engine.RegisterCoreDetector 注入即可参与检测链。
//
// 接入示例（见 docs/features/plugin-guide.md）：
//
//	engine, _ := firewall.NewEngine(siteName, cfg)
//	engine.RegisterCoreDetector(customdetector.New("X-Scanner", true))
package customdetector

import (
	"net/http"
	"strings"

	"prerender-shield/internal/firewall/types"
)

// HeaderDetector 命中指定请求头（值非空）时产生一条自定义威胁。
type HeaderDetector struct {
	name   string
	header string
}

// New 创建示例检测器：当请求携带 header（默认 "X-Scanner"）时判定为威胁。
func New(name, header string) *HeaderDetector {
	if name == "" {
		name = "custom-header"
	}
	if header == "" {
		header = "X-Scanner"
	}
	return &HeaderDetector{name: name, header: header}
}

// Name 检测器名称（同名注册会覆盖旧实现，可用于热更新）
func (d *HeaderDetector) Name() string { return d.name }

// Detect 检测请求：请求头存在即返回 high 级别威胁
func (d *HeaderDetector) Detect(req *http.Request) ([]types.Threat, error) {
	if req == nil {
		return nil, nil
	}
	if v := strings.TrimSpace(req.Header.Get(d.header)); v != "" {
		return []types.Threat{{
			Type:     "plugin_custom",
			Message:  "request carries " + d.header + " header",
			Severity: "high",
			RuleID:   d.name,
		}}, nil
	}
	return nil, nil
}
