package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"prerender-shield/internal/logging"
)

// Mutate 事务性修改配置 (P0-3)
// mutate 回调返回 (新配置, error)：
//   - 回调内修改完成后必须返回 *Config (建议基于 GetConfig() 深拷贝再修改)
//   - 回调返回 error 时，本次 Mutate 不会持久化，内存中也不会应用
//   - 回调返回 nil 时，会先持久化到磁盘，成功后再原子化更新内存
func (cm *ConfigManager) Mutate(mutate func(c *Config) (*Config, error)) error {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()

	// 拷贝当前配置作为基础
	base := deepCopyConfig(cm.config)
	newCfg, err := mutate(base)
	if err != nil {
		return fmt.Errorf("mutate callback: %w", err)
	}
	if newCfg == nil {
		return fmt.Errorf("mutate callback returned nil config")
	}

	// 持久化到文件 (若已知配置文件路径)
	if cm.configPath != "" {
		if err := saveConfigToFile(cm.configPath, newCfg); err != nil {
			return fmt.Errorf("save config: %w", err)
		}
		if info, err := os.Stat(cm.configPath); err == nil {
			cm.lastModified = info.ModTime()
		}
	}

	// 同步保存站点配置到 Redis (与 SaveConfig 行为保持一致)
	if cm.redisClient != nil {
		if data, err := yaml.Marshal(newCfg.Sites); err == nil {
			ctx := cm.redisClient.Context()
			if err := cm.redisClient.GetRawClient().Set(ctx, "prerender:config:sites", data, 0).Err(); err != nil {
				logging.DefaultLogger.Error("Failed to save sites to Redis: %v", err)
			}
		}
	}

	// 持久化成功后再原子化切换内存中的配置
	cm.config = newCfg

	// 异步通知监听者 (用 goroutine 避免长时间持锁)
	for _, h := range cm.handlers {
		go h(newCfg)
	}
	return nil
}

// saveConfigToFile 写入配置 (P0-3: 使用临时文件+rename 实现原子化)
func saveConfigToFile(path string, cfg *Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal yaml: %w", err)
	}

	// 计算校验和，写入元信息 (P0-3: 增加完整性验证能力)
	sum := sha256.Sum256(data)
	header := fmt.Sprintf("# checksum: sha256:%s\n# last_modified: %s\n",
		hex.EncodeToString(sum[:]),
		time.Now().UTC().Format(time.RFC3339),
	)
	final := append([]byte(header), data...)

	tmp := path + ".tmp." + fmt.Sprintf("%d", time.Now().UnixNano())
	if err := os.WriteFile(tmp, final, 0o600); err != nil {
		return fmt.Errorf("write tmp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// deepCopyConfig 深拷贝配置 (P0-3: 防止 Mutate 内部修改污染到原对象)
func deepCopyConfig(c *Config) *Config {
	if c == nil {
		return nil
	}
	// 优先用 JSON 序列化/反序列化做深拷贝，简单可靠
	data, err := json.Marshal(c)
	if err != nil {
		// 极端回退：直接返回原对象 (不理想但至少不崩溃)
		return c
	}
	var out Config
	if err := json.Unmarshal(data, &out); err != nil {
		return c
	}
	return &out
}

// VerifyConfigIntegrity 校验配置文件完整性 (P0-3 配套：防止损坏配置)
func VerifyConfigIntegrity(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.SplitN(string(data), "\n", 4)
	if len(lines) < 3 {
		return fmt.Errorf("config file too short to contain header")
	}
	// 查找 checksum 行
	for _, l := range lines[:2] {
		if strings.HasPrefix(l, "# checksum: sha256:") {
			expected := strings.TrimSpace(strings.TrimPrefix(l, "# checksum: sha256:"))
			// 头部为两行注释：文件 = "line1\nline2\n" + body，
			// body 即第二次换行后的全部内容（SplitN 第 3 段）。
			// 历史缺陷：取 parts[3] 多跳过一行，任何含换行的配置永远校验失败。
			parts := strings.SplitN(string(data), "\n", 3)
			if len(parts) < 3 {
				return fmt.Errorf("invalid config body")
			}
			actualSum := sha256.Sum256([]byte(parts[2]))
			actual := hex.EncodeToString(actualSum[:])
			if actual != expected {
				return fmt.Errorf("config checksum mismatch: expected=%s, actual=%s", expected, actual)
			}
			return nil
		}
	}
	// 旧文件无 header, 直接通过
	return nil
}
