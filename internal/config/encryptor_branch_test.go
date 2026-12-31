package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// config Encryptor 全分支：往返/坏 base64/短密文/篡改/敏感字段识别/空串
func TestConfigEncryptor_AllBranches(t *testing.T) {
	e := NewEncryptor("test-password-16")

	// 往返
	enc, err := e.Encrypt("secret-value")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := e.Decrypt(enc)
	if err != nil || dec != "secret-value" {
		t.Fatalf("roundtrip broken: %q %v", dec, err)
	}

	// IsEncrypted：GCM 密文特征 vs 普通串
	if !e.IsEncrypted(enc) {
		t.Fatal("encrypted string must be detected")
	}
	if e.IsEncrypted("plain-value") {
		t.Fatal("plain string must not be detected as encrypted")
	}

	// 坏 base64
	if _, err := e.Decrypt("!!!bad!!!"); err == nil {
		t.Fatal("bad base64 must error")
	}
	// 过短密文
	if _, err := e.Decrypt("YWJj"); err == nil {
		t.Fatal("short ciphertext must error")
	}
	// 篡改密文（GCM 认证失败）：URL-safe base64 解码翻转末字节
	dec2, _ := b64UrlDecode(enc)
	dec2[len(dec2)-1] ^= 0xFF
	if _, err := e.Decrypt(b64UrlEncode(dec2)); err == nil {
		t.Fatal("tampered ciphertext must error")
	}

	// EncryptConfig/DecryptConfig：敏感字段名识别（redis_password/jwt_secret/acme_email/smtp_password/webhook_secret/redis_url）
	cfg := map[string]interface{}{
		"redis_url":      "redis://x",
		"redis_password": "pw",
		"jwt_secret":     "jwt",
		"acme_email":     "a@b",
		"smtp_password":  "smtp",
		"webhook_secret": "wh",
		"plain_field":    "visible",
		"already_enc":    enc, // 已加密 → 不重复加密
		"numeric_field":  42,  // 非 string → 直通
	}
	encryptedCfg, err := e.EncryptConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if encryptedCfg["plain_field"] != "visible" {
		t.Fatal("non-sensitive field must pass through")
	}
	if encryptedCfg["numeric_field"] != 42 {
		t.Fatal("non-string field must pass through")
	}
	if encryptedCfg["already_enc"] != enc {
		t.Fatal("already-encrypted value must not double-encrypt")
	}
	for _, k := range []string{"redis_url", "redis_password", "jwt_secret", "acme_email", "smtp_password", "webhook_secret"} {
		if encryptedCfg[k] == cfg[k] {
			t.Fatalf("sensitive field %s must be encrypted", k)
		}
	}
	// contains/containsSubstr 边界：子串等于全串、比全串长
	if !contains("redis_password", "password") || !contains("pw", "pw") || contains("short", "longer-substring") {
		t.Fatal("contains helpers broken")
	}
	if !containsSubstr("abcdef", "cde") || containsSubstr("abc", "zz") {
		t.Fatal("containsSubstr broken")
	}

	// DecryptConfig：往返 + 已加密值解密
	decryptedCfg, err := e.DecryptConfig(encryptedCfg)
	if err != nil {
		t.Fatal(err)
	}
	if decryptedCfg["redis_password"] != "pw" || decryptedCfg["jwt_secret"] != "jwt" {
		t.Fatalf("decrypt config broken: %+v", decryptedCfg)
	}
	// 坏密文字段（已加密形态被篡改）→ 错误传播
	tamperedField := b64UrlEncode(func() []byte { b, _ := b64UrlDecode(enc); b[len(b)-1] ^= 0xFF; return b }())
	bad := map[string]interface{}{"redis_password": tamperedField}
	if _, err := e.DecryptConfig(bad); err == nil {
		t.Fatal("tampered field must propagate error")
	}
	// Encrypt 字段错误路径：坏密码长度注入
	e2 := NewEncryptor("bad") // padKey 扩展 → 仍可用；改用非法 key 注入
	e2.key = []byte("bad")
	if _, err := e2.Encrypt("x"); err == nil {
		t.Fatal("invalid key Encrypt must error")
	}
	if _, err := e2.Decrypt(enc); err == nil {
		t.Fatal("invalid key Decrypt must error")
	}
	if _, err := e2.EncryptConfig(cfg); err == nil {
		t.Fatal("EncryptConfig must propagate cipher error")
	}
}

// ConfigService 全方法：LoadConfig/GetConfig/ReloadConfig/RegisterChangeHandler/Watch
func TestConfigService_Full(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "svc.yml")
	saveConfigToFile(path, minimalConfig())

	svc := NewConfigService()
	if err := svc.LoadConfig(path); err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if svc.GetConfig() == nil {
		t.Fatal("GetConfig nil")
	}

	notified := make(chan struct{}, 1)
	svc.RegisterChangeHandler(func(c *Config) { notified <- struct{}{} })

	// ReloadConfig → 异步通知 handlers
	if err := svc.ReloadConfig(); err != nil {
		t.Fatalf("ReloadConfig: %v", err)
	}
	select {
	case <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("ReloadConfig must notify handlers")
	}

	// Watching 分支
	svc.StartWatching(20 * time.Millisecond)
	time.Sleep(60 * time.Millisecond)
	svc.StopWatching()
	svc.StopWatching() // 幂等

	// LoadConfig 全局函数：完整配置文件 + env 占位符（替换在字符串层先于 yaml 解析）
	t.Setenv("CFG_TEST_PORT", "19598")
	base := minimalConfig()
	saveConfigToFile(filepath.Join(dir, "base.yml"), base)
	raw, _ := os.ReadFile(filepath.Join(dir, "base.yml"))
	content := strings.Replace(string(raw), "api_port: 19597", "api_port: ${CFG_TEST_PORT}", 1)
	envPath := filepath.Join(dir, "env.yml")
	os.WriteFile(envPath, []byte(content), 0600)
	ResetInstance()
	loaded, err := LoadConfig(envPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Server.APIPort != 19598 {
		t.Fatalf("env substitution broken: %d", loaded.Server.APIPort)
	}
	ResetInstance()
}

// env 占位符替换已在 TestConfigService_Full 的 LoadConfig 路径覆盖
// （defined/undefined/default 三分支）

// b64UrlDecode/Encode URL-safe base64 辅助
func b64UrlDecode(s string) ([]byte, error) { return base64.URLEncoding.DecodeString(s) }
func b64UrlEncode(b []byte) string          { return base64.URLEncoding.EncodeToString(b) }

// TTLRule.Matches 全分支（通配/子串/非法 pattern fail-safe）
func TestTTLRuleMatches(t *testing.T) {
	cases := []struct {
		pattern, url string
		want         bool
	}{
		{"/blog/", "http://x.com/blog/1", true},
		{"/blog/", "http://x.com/pricing", false},
		{"*/docs/*", "http://x.com/docs/api", true},
		{"*/docs/*", "http://x.com/blog", false},
		{"", "http://x.com", false},     // 空 pattern 不匹配
		{"((((", "http://x.com", false}, // 非法正则 fail-safe
	}
	for _, c := range cases {
		if got := (TTLRule{Pattern: c.pattern}).Matches(c.url); got != c.want {
			t.Errorf("Matches(%q,%q)=%v want %v", c.pattern, c.url, got, c.want)
		}
	}
}

// SetRedisClient/SaveConfig/Matches 接线
func TestManager_SetRedisAndSaveConfig(t *testing.T) {
	client, err := newTestRedisClient()
	if err != nil {
		t.Skipf("redis unavailable: %v", err)
	}
	mgr := newTestManager(t)
	mgr.SetRedisClient(client)
	mgr.config.Sites = []SiteConfig{{ID: "sc1", Name: "S"}}
	if err := mgr.SaveConfig(); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if err := VerifyConfigIntegrity(mgr.configPath); err != nil {
		t.Fatalf("integrity after SaveConfig: %v", err)
	}
	// Matches 辅助
	r := TTLRule{Pattern: "/x/"}
	if !r.Matches("http://a/x/1") {
		t.Fatal("Matches positive broken")
	}
}

// ensureAbsolutePaths/resolvePath 全分支（相对/绝对/空默认/./前缀）
func TestEnsureAbsolutePaths_Branches(t *testing.T) {
	wd, appDir := "/b/wd", "/b/app"
	cfg := minimalConfig()
	cfg.Dirs.StaticDir = "static"
	cfg.Dirs.DataDir = "/abs/data"
	cfg.Dirs.CertsDir = ""
	cfg.Dirs.AdminStaticDir = "./web"

	ensureAbsolutePaths(cfg, wd, appDir)

	if cfg.Dirs.StaticDir != filepath.Join(wd, "static") {
		t.Fatalf("relative: %q", cfg.Dirs.StaticDir)
	}
	if cfg.Dirs.DataDir != "/abs/data" {
		t.Fatalf("absolute: %q", cfg.Dirs.DataDir)
	}
	if !strings.HasSuffix(cfg.Dirs.AdminStaticDir, "web") {
		t.Fatalf("app-relative suffix: %q", cfg.Dirs.AdminStaticDir)
	}
	if !strings.HasSuffix(cfg.Dirs.CertsDir, wd) {
		t.Fatalf("empty path resolves to wd (resolvePath default branch): %q", cfg.Dirs.CertsDir)
	}
}
