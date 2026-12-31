package redisutil

import (
	"strconv"
	"strings"

	"prerender-shield/internal/redis"
)

// ParseRedisURL 从 Redis URL 字符串解析连接参数
// 支持格式：redis://password@host:port/db
// 支持传入可选连接池配置
// 当 URL 未显式携带 db 段时，使用默认逻辑库 0。
func ParseRedisURL(redisURL string, pool ...redis.PoolConfig) (*redis.Client, error) {
	return ParseRedisURLWithDB(redisURL, 0, pool...)
}

// ParseRedisURLWithDB 从 Redis URL 字符串解析连接参数，并支持默认逻辑库回退。
// 优先级：URL 显式携带的 /db 段 > defaultDB（对应配置 cache.redis_db）> 0。
// 修复：此前 cache.redis_db 配置被声明、写入文档但从未生效，redis 客户端始终按
// redis_url 建连（无 /db 则恒为 db0），导致用户无法通过配置选择逻辑库。
func ParseRedisURLWithDB(redisURL string, defaultDB int, pool ...redis.PoolConfig) (*redis.Client, error) {
	redisURL = strings.TrimPrefix(redisURL, "redis://")

	host := "localhost:6379"
	password := ""
	db := defaultDB

	parts := strings.Split(redisURL, "/")
	if len(parts) >= 1 {
		addrPart := parts[0]
		if strings.Contains(addrPart, "@") {
			pwHost := strings.SplitN(addrPart, "@", 2)
			password = pwHost[0]
			host = pwHost[1]
		} else {
			host = addrPart
		}
	}
	if len(parts) >= 2 && parts[1] != "" {
		var err error
		db, err = strconv.Atoi(parts[1])
		if err != nil {
			return nil, err
		}
	}

	if len(pool) > 0 {
		return redis.NewClientWithPool(host, password, db, pool[0])
	}
	return redis.NewClient(host, password, db)
}
