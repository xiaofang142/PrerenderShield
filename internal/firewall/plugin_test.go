package firewall

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"prerender-shield/internal/firewall/types"
)

type stubDetector struct {
	name   string
	threat *types.Threat
}

func (s *stubDetector) Name() string { return s.name }
func (s *stubDetector) Detect(req *http.Request) ([]types.Threat, error) {
	if s.threat == nil {
		return nil, nil
	}
	return []types.Threat{*s.threat}, nil
}

func newPluginTestEngine() *Engine {
	return &Engine{
		SiteName:       "plugin-site",
		owaspDetectors: map[string]OWASPDetector{},
		coreDetectors:  []CoreDetector{},
	}
}

func TestEngine_RegisterCoreDetector_HotReplace(t *testing.T) {
	e := newPluginTestEngine()

	e.RegisterCoreDetector(&stubDetector{name: "plugin-a"})
	e.RegisterCoreDetector(&stubDetector{name: "plugin-b"})
	assert.ElementsMatch(t, []string{"plugin-a", "plugin-b"}, e.ListCoreDetectors())

	// 同名注册 → 替换（热加载语义）
	e.RegisterCoreDetector(&stubDetector{name: "plugin-a", threat: &types.Threat{Type: "plugin", Severity: "high", RuleID: "plugin-a"}})
	assert.ElementsMatch(t, []string{"plugin-a", "plugin-b"}, e.ListCoreDetectors())

	req := httptest.NewRequest(http.MethodGet, "/anything", nil)
	res, err := e.CheckRequest(req)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.False(t, res.Allow, "custom detector threat must block request")
	require.NotEmpty(t, res.Threats)
	assert.Equal(t, "plugin-a", res.Threats[0].RuleID)

	// 注销后不再命中
	e.UnregisterCoreDetector("plugin-a")
	assert.Equal(t, []string{"plugin-b"}, e.ListCoreDetectors())
	res2, err := e.CheckRequest(httptest.NewRequest(http.MethodGet, "/anything-2", nil))
	require.NoError(t, err)
	assert.True(t, res2.Allow)
}

func TestEngine_RegisterCoreDetector_NilSafe(t *testing.T) {
	e := newPluginTestEngine()
	e.RegisterCoreDetector(nil)
	e.UnregisterCoreDetector("")
	assert.Empty(t, e.ListCoreDetectors())
}
