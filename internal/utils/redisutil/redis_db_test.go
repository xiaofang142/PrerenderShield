package redisutil

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// TestParseRedisURLWithDB_DefaultDBFallback 验证：URL 未显式携带 /db 段时，回退使用 defaultDB（cache.redis_db）。
// 修复前 redis_db 配置被声明/文档化却从未生效，此处用真实 Redis 标记键证明逻辑库选择生效。
func TestParseRedisURLWithDB_DefaultDBFallback(t *testing.T) {
	const defaultDB = 12
	marker := fmt.Sprintf("redisutil_defaultdb_%s", uuid.New().String())

	c12, err := ParseRedisURLWithDB("redis://localhost:6379", defaultDB)
	if err != nil {
		t.Skipf("redis not available, skipping integration check: %v", err)
	}
	defer c12.Close()
	assert.NoError(t, c12.Set(marker, "x", 0))
	defer c12.Del(marker)

	c0, err := ParseRedisURLWithDB("redis://localhost:6379", 0)
	assert.NoError(t, err)
	defer c0.Close()

	got12, _ := c12.Get(marker)
	got0, _ := c0.Get(marker)
	assert.Equal(t, "x", got12, "marker should be visible on defaultDB")
	assert.Equal(t, "", got0, "marker must NOT leak into db0 when defaultDB=12 chosen")
}

// TestParseRedisURLWithDB_URLWins 验证：URL 显式携带 /db 段时，以 URL 为准（defaultDB 仅作回退，不覆盖 URL）。
func TestParseRedisURLWithDB_URLWins(t *testing.T) {
	const fallbackDB = 12
	marker := fmt.Sprintf("redisutil_urlwins_%s", uuid.New().String())

	c0, err := ParseRedisURLWithDB("redis://localhost:6379/0", fallbackDB)
	if err != nil {
		t.Skipf("redis not available, skipping integration check: %v", err)
	}
	defer c0.Close()
	assert.NoError(t, c0.Set(marker, "x", 0))
	defer c0.Del(marker)

	c12, err := ParseRedisURLWithDB("redis://localhost:6379", fallbackDB)
	assert.NoError(t, err)
	defer c12.Close()

	got0, _ := c0.Get(marker)
	got12, _ := c12.Get(marker)
	assert.Equal(t, "x", got0, "URL /0 must select db0")
	assert.Equal(t, "", got12, "marker must NOT land on fallback DB when URL specifies db0")
}

// TestParseRedisURLWithDB_InvalidDBNumber 验证：URL 的 db 段非法时应报错，与旧行为一致。
func TestParseRedisURLWithDB_InvalidDBNumber(t *testing.T) {
	_, err := ParseRedisURLWithDB("redis://localhost:6379/invalid", 5)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "invalid syntax")
}

// TestParseRedisURL_DelegatesToDefaultDBZero 验证：旧函数 ParseRedisURL 行为不变（默认 DB 0）。
func TestParseRedisURL_DelegatesToDefaultDBZero(t *testing.T) {
	marker := fmt.Sprintf("redisutil_legacy_%s", uuid.New().String())
	c, err := ParseRedisURL("redis://localhost:6379")
	if err != nil {
		t.Skipf("redis not available: %v", err)
	}
	defer c.Close()
	assert.NoError(t, c.Set(marker, "x", time.Second))
	defer c.Del(marker)
	v, _ := c.Get(marker)
	assert.Equal(t, "x", v)
}
