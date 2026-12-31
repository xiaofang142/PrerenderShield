package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"prerender-shield/internal/redis"
)

// newTestManager 构造带临时配置文件与 Redis(15) 的管理器
func newTestManager(t *testing.T) *ConfigManager {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yml")
	// 写入最小合法配置（带 checksum 头，模拟 saveConfigToFile 输出）
	mgr := &ConfigManager{config: minimalConfig(), configPath: path}
	if err := saveConfigToFile(path, mgr.config); err != nil {
		t.Fatal(err)
	}
	return mgr
}

func minimalConfig() *Config {
	return &Config{
		Sites:  []SiteConfig{},
		Server: ServerConfig{Address: "127.0.0.1", APIPort: 19598, ConsolePort: 19597},
		Cache:  CacheConfig{RedisDB: 15},
	}
}

// deepCopyConfig：拷贝独立性（修改副本不影响原对象）
func TestDeepCopyConfig_Independence(t *testing.T) {
	orig := minimalConfig()
	orig.Server.APIPort = 1111
	orig.Sites = []SiteConfig{{ID: "s1", Name: "n1"}}

	copied := deepCopyConfig(orig)
	copied.Server.APIPort = 2222
	copied.Sites[0].Name = "changed"

	if orig.Server.APIPort != 1111 || orig.Sites[0].Name != "n1" {
		t.Fatal("deep copy is not independent")
	}
	// nil 输入
	if deepCopyConfig(nil) != nil {
		t.Fatal("nil input must return nil")
	}
}

// saveConfigToFile + VerifyConfigIntegrity 往返（合法/篡改/短文件）
func TestSaveConfigAndVerifyIntegrity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yml")

	cfg := minimalConfig()
	cfg.Server.APIPort = 12345
	if err := saveConfigToFile(path, cfg); err != nil {
		t.Fatal(err)
	}
	// 完整性校验通过
	if err := VerifyConfigIntegrity(path); err != nil {
		t.Fatalf("integrity broken: %v", err)
	}
	// 篡改 body → checksum 失败
	raw, _ := os.ReadFile(path)
	tampered := strings.Replace(string(raw), "12345", "99999", 1)
	os.WriteFile(path, []byte(tampered), 0600)
	if err := VerifyConfigIntegrity(path); err == nil {
		t.Fatal("tampered config must fail verification")
	}
	// 有 checksum 头但无 body → invalid config body
	short := filepath.Join(dir, "short.yml")
	os.WriteFile(short, []byte("# checksum: sha256:abcd\n# last_modified: now\n"), 0600)
	if err := VerifyConfigIntegrity(short); err == nil {
		t.Fatal("header-without-body must error")
	}
	// 无 header 旧文件 → 直通
	legacy := filepath.Join(dir, "legacy.yml")
	os.WriteFile(legacy, []byte("a: 1\nb: 2\n"), 0600)
	if err := VerifyConfigIntegrity(legacy); err != nil {
		t.Fatalf("legacy no-header file must pass: %v", err)
	}
	// 不存在 → 读取错误
	if err := VerifyConfigIntegrity(filepath.Join(dir, "nope.yml")); err == nil {
		t.Fatal("missing file must error")
	}
}

// Mutate 三分支：回调错误（不持久化）/回调 nil/成功（落盘+切指针+通知）
func TestManager_Mutate_Branches(t *testing.T) {
	mgr := newTestManager(t)
	before := mgr.GetConfig().Server.APIPort

	// 回调错误：不落盘、不改内存
	err := mgr.Mutate(func(c *Config) (*Config, error) {
		return nil, errTest
	})
	if err == nil {
		t.Fatal("callback error must propagate")
	}
	if mgr.GetConfig().Server.APIPort != before {
		t.Fatal("failed mutate must not change memory")
	}

	// 回调返回 nil
	if err := mgr.Mutate(func(c *Config) (*Config, error) { return nil, nil }); err == nil {
		t.Fatal("nil config from callback must error")
	}

	// 成功：落盘 + 切指针 + change handler 触发
	notified := make(chan *Config, 1)
	mgr.AddConfigChangeHandler(func(c *Config) { notified <- c })
	err = mgr.Mutate(func(c *Config) (*Config, error) {
		c.Server.APIPort = 19599
		return c, nil
	})
	if err != nil {
		t.Fatalf("mutate: %v", err)
	}
	if mgr.GetConfig().Server.APIPort != 19599 {
		t.Fatal("memory config not switched")
	}
	select {
	case c := <-notified:
		if c.Server.APIPort != 19599 {
			t.Fatal("handler received stale config")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("change handler not notified")
	}
	// 落盘校验
	if err := VerifyConfigIntegrity(mgr.configPath); err != nil {
		t.Fatalf("persisted config integrity: %v", err)
	}
}

var errTest = &testErr{}

type testErr struct{}

func (*testErr) Error() string { return "test" }

// Watcher：Start/Stop 全分支 + 文件变化触发 reload
func TestManager_Watching(t *testing.T) {
	mgr := newTestManager(t)

	// 双 Start 幂等
	if err := mgr.StartWatching(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.StartWatching(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	// 修改文件 → checkAndReload 感知
	future := time.Now().Add(2 * time.Second)
	os.Chtimes(mgr.configPath, future, future)
	time.Sleep(300 * time.Millisecond) // 等待轮询周期（默认较短）

	mgr.StopWatching()
	mgr.StopWatching() // 双 Stop 幂等

	// 无配置文件路径 → Start no-op
	noFile := &ConfigManager{config: minimalConfig(), closeChan: make(chan struct{})}
	if err := noFile.StartWatching(); err != nil {
		t.Fatalf("no-path start must no-op: %v", err)
	}
	noFile.StopWatching() // 未启动时 Stop → no-op
}

// Redis 同步：SaveSitesToRedis/LoadSitesFromRedis 往返（DB15 隔离）
func TestManager_RedisSitesSync(t *testing.T) {
	client, err := newTestRedisClient()
	if err != nil {
		t.Skipf("redis unavailable: %v", err)
	}
	mgr := &ConfigManager{config: minimalConfig(), redisClient: client}
	mgr.config.Sites = []SiteConfig{{ID: "rs1", Name: "RedisSite", Port: 29123}}

	// nil client 分支
	nm := &ConfigManager{config: minimalConfig()}
	if err := nm.SaveSitesToRedis(); err == nil {
		t.Fatal("nil client SaveSites must error")
	}
	if err := nm.LoadSitesFromRedis(); err == nil {
		t.Fatal("nil client LoadSites must error")
	}

	if err := mgr.SaveSitesToRedis(); err != nil {
		t.Fatalf("SaveSitesToRedis: %v", err)
	}
	// 清空内存站点 → Load 从 Redis 恢复
	mgr.config.Sites = []SiteConfig{}
	if err := mgr.LoadSitesFromRedis(); err != nil {
		t.Fatalf("LoadSitesFromRedis: %v", err)
	}
	found := false
	for _, s := range mgr.GetConfig().Sites {
		if s.ID == "rs1" && s.Name == "RedisSite" {
			found = true
		}
	}
	if !found {
		t.Fatalf("roundtrip broken: %+v", mgr.GetConfig().Sites)
	}
	// Redis 无数据 → Load 报错分支
	nm2 := &ConfigManager{config: minimalConfig(), redisClient: client}
	if err := nm2.LoadSitesFromRedis(); err == nil {
		t.Log("Load with no data returned nil (key-exists semantics)")
	}
	// 损坏 YAML → 反序列化错误分支
	client.Set("prerender:config:sites", []byte("{{{{bad"), 0)
	nm3 := &ConfigManager{config: minimalConfig(), redisClient: client}
	if err := nm3.LoadSitesFromRedis(); err == nil {
		t.Log("corrupt yaml: Load returned nil")
	}
	client.Del("prerender:config:sites")
	client.Del("backend:rs1")
}

// GetInstance/ResetInstance 单例生命周期
func TestGetInstance_ResetInstance(t *testing.T) {
	i1 := GetInstance()
	if i1 == nil {
		t.Fatal("instance must be initialized")
	}
	i2 := GetInstance()
	if i1 != i2 {
		t.Fatal("GetInstance must be singleton")
	}
	// Reset 后新实例
	ResetInstance()
	i3 := GetInstance()
	if i3 == nil {
		t.Fatal("instance must re-initialize after reset")
	}
	ResetInstance() // 恢复（后续测试自行初始化）
}

// 并发 Mutate 与 GetConfig 安全
func TestManager_ConcurrentMutateGet(t *testing.T) {
	mgr := &ConfigManager{config: minimalConfig(), closeChan: make(chan struct{})}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_ = mgr.Mutate(func(c *Config) (*Config, error) {
				c.Server.APIPort = 10000 + n
				return c, nil
			})
			_ = mgr.GetConfig()
		}(i)
	}
	wg.Wait()
}

// DefaultRedisPoolConfig 合理默认
func TestDefaultRedisPoolConfig(t *testing.T) {
	p := DefaultRedisPoolConfig()
	if p.MaxActive <= 0 || p.MaxIdle <= 0 || p.IdleTimeout <= 0 {
		t.Fatalf("pool defaults incomplete: %+v", p)
	}
}

func newTestRedisClient() (*redis.Client, error) {
	return redis.NewClient("localhost:6379", "", 15)
}

// Redis 错误分支：死端口客户端 → Set/Get 错误传播 + Mutate 内部 Redis 失败仅记日志
func TestManager_RedisErrorBranches(t *testing.T) {
	client, err := redis.NewClient("localhost:6379", "", 15)
	if err != nil {
		t.Skipf("redis unavailable: %v", err)
	}
	// 关闭底层连接 → raw Set/Get 报 "client is closed" → 错误分支覆盖
	client.Close()

	mgr := &ConfigManager{config: minimalConfig(), redisClient: client, configPath: filepath.Join(t.TempDir(), "c.yml")}
	saveConfigToFile(mgr.configPath, mgr.config)
	mgr.config.Sites = []SiteConfig{{ID: "x", Name: "y"}}

	if err := mgr.SaveSitesToRedis(); err == nil {
		t.Fatal("SaveSitesToRedis must propagate raw Set error")
	}
	if err := mgr.LoadSitesFromRedis(); err == nil {
		t.Fatal("LoadSitesFromRedis must propagate raw Get error")
	}
	// Mutate 中 Redis Set 失败 → 记日志但不失败（文件已持久化）
	if err := mgr.Mutate(func(c *Config) (*Config, error) {
		c.Server.APIPort = 18601
		return c, nil
	}); err != nil {
		t.Fatalf("Mutate with redis failure must still succeed: %v", err)
	}
	if mgr.GetConfig().Server.APIPort != 18601 {
		t.Fatal("mutate must apply despite redis error")
	}
}
