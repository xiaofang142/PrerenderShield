package controllers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"prerender-shield/internal/config"
	"prerender-shield/internal/screen"
)

func newTestScreenController() *ScreenController {
	cfg := &config.Config{}
	svc := screen.NewService(nil, func() *config.Config { return cfg }, nil)
	return NewScreenControllerWithService(svc)
}

func setupScreenRouter(c *ScreenController) *gin.Engine {
	r := ginNewRouter()
	r.GET("/overview", c.GetOverview)
	r.GET("/bigscreen", c.GetBigScreen)
	r.GET("/realtime", c.GetRealtime)
	return r
}

func TestScreenController_GetOverview(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := setupScreenRouter(newTestScreenController())

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/overview?range=today", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"trafficSeries"`)
	assert.Contains(t, w.Body.String(), `"summary"`)

	// 非法参数返回 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/overview?range=bogus", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "unsupported range")

	// 自定义范围缺少参数返回 400
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/overview?range=custom", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestScreenController_GetBigScreen(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := setupScreenRouter(newTestScreenController())

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/bigscreen", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `"stats"`)
	assert.Contains(t, body, `"trend7d"`)
	assert.Contains(t, body, `"blockTypes"`)
	assert.Contains(t, body, `"realtimeDefense"`)
}

func TestScreenController_GetRealtime(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := setupScreenRouter(newTestScreenController())

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/realtime", nil)
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"qps"`)
	assert.Contains(t, w.Body.String(), `"bandwidth"`)
}

func TestNewScreenController_NilRedis(t *testing.T) {
	c := NewScreenController(func() *config.Config { return &config.Config{} }, nil, nil)
	assert.NotNil(t, c)
	assert.NotNil(t, c.svc)
}
