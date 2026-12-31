package redis_test

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	redis "prerender-shield/internal/redis"
)

// TestClient_ClearSiteCache 验证 ClearSiteCache 精确清除指定站点的爬虫渲染缓存，
// 且不影响其他站点缓存与无关键。
func TestClient_ClearSiteCache(t *testing.T) {
	client, err := redis.NewClient("localhost:6379", "", 0)
	if err != nil {
		t.Skipf("redis not available: %v", err)
	}
	defer client.Close()

	siteID := "c12clearcache_" + uuid.New().String()
	otherSiteID := "c12other_" + uuid.New().String()
	unrelated := "unrelated_" + uuid.New().String()

	must := func(e error) { assert.NoError(t, e) }
	must(client.Set(fmt.Sprintf("cache:%s:/", siteID), "html-a", 0))
	must(client.Set(fmt.Sprintf("cache:%s:/page2", siteID), "html-b", 0))
	must(client.Set(fmt.Sprintf("cache:%s:/:meta", siteID), "meta", 0))
	must(client.Set(fmt.Sprintf("cache:%s:/x", otherSiteID), "other", 0))
	must(client.Set(unrelated, "keep", 0))
	defer client.Del(unrelated)
	defer client.SetRemove(fmt.Sprintf("cache:%s", siteID), "x")

	assert.NoError(t, client.ClearSiteCache(siteID))

	// 目标站点的缓存键全部清除
	for _, k := range []string{
		fmt.Sprintf("cache:%s:/", siteID),
		fmt.Sprintf("cache:%s:/page2", siteID),
		fmt.Sprintf("cache:%s:/:meta", siteID),
	} {
		v, _ := client.Get(k)
		assert.Empty(t, v, "key %s should be cleared", k)
	}
	// 其他站点与无关键保留
	vOther, _ := client.Get(fmt.Sprintf("cache:%s:/x", otherSiteID))
	assert.Equal(t, "other", vOther, "other site cache must survive")
	vKeep, _ := client.Get(unrelated)
	assert.Equal(t, "keep", vKeep, "unrelated key must survive")

	// 清理其他站点测试键
	must(client.Del(fmt.Sprintf("cache:%s:/x", otherSiteID)))
}
