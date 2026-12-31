package firewall

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newJSONTestEngine(t *testing.T) *Engine {
	t.Helper()
	e, err := NewEngine("json-body-test", Config{RulesPath: t.TempDir()})
	require.NoError(t, err)
	return e
}

func TestEngine_JSONBodyDetected(t *testing.T) {
	e := newJSONTestEngine(t)

	// JSON 体内的 XSS / SQLi 应被检出并阻断
	for _, tc := range []struct{ name, body string }{
		{"xss", `{"comment":"<script>alert(1)</script>"}`},
		{"sqli", `{"id":"1 UNION SELECT password FROM users"}`},
		{"proto", `{"__proto__":{"isAdmin":true}}`},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/comments", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Mozilla/5.0")
		res, err := e.CheckRequest(req)
		require.NoError(t, err)
		assert.False(t, res.Allow, tc.name+": JSON body attack must be blocked")
	}

	// 正常 JSON 请求不误报
	req := httptest.NewRequest(http.MethodPost, "/api/comments", strings.NewReader(`{"article_id":42,"content":"Great article, thanks!"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	res, err := e.CheckRequest(req)
	require.NoError(t, err)
	assert.True(t, res.Allow, "benign JSON must pass")
}

func TestEngine_SemicolonQueryDetected(t *testing.T) {
	e := newJSONTestEngine(t)

	// Go 的 url.Query() 会丢弃含分号的参数：仍应通过 RawQuery 逐值扫描拦截
	req := httptest.NewRequest(http.MethodGet, "/api/item?id=1;WAITFOR%20DELAY%20%270:0:5%27--", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	res, err := e.CheckRequest(req)
	require.NoError(t, err)
	assert.False(t, res.Allow, "semicolon time-based SQLi must be blocked")

	// 带正常 &sort= 的查询不得因 &sort 被误判为命令注入
	req2 := httptest.NewRequest(http.MethodGet, "/products?page=2&sort=price", nil)
	req2.Header.Set("User-Agent", "Mozilla/5.0")
	res2, err := e.CheckRequest(req2)
	require.NoError(t, err)
	assert.True(t, res2.Allow, "benign query with &sort must pass")
}
