package config

import (
	"os"
	"time"

	"prerender-shield/internal/logging"

	"gopkg.in/yaml.v3"
)

// StartWatching 开始监控配置文件变化
func (cm *ConfigManager) StartWatching() error {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()

	if cm.configPath == "" {
		return nil // 没有配置文件，无需监控
	}

	if cm.watcherRunning {
		return nil // 已经在监控
	}

	// closeChan 可能未初始化（非 GetInstance 构造路径）——否则 StopWatching 会 close(nil) panic
	if cm.closeChan == nil {
		cm.closeChan = make(chan struct{})
	}
	cm.watcherRunning = true
	go cm.watchConfig()
	return nil
}

// StopWatching 停止监控配置文件变化
func (cm *ConfigManager) StopWatching() {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()

	if !cm.watcherRunning {
		return
	}

	cm.watcherRunning = false
	close(cm.closeChan)
	cm.closeChan = make(chan struct{}) // 重置通道
}

// watchConfig 监控配置文件变化
func (cm *ConfigManager) watchConfig() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	// closeChan 会被 StopWatching 关闭并替换，这里必须在锁内取快照，
	// 避免与 StopWatching 对该字段的数据竞争
	cm.mutex.Lock()
	closeCh := cm.closeChan
	cm.mutex.Unlock()

	for {
		select {
		case <-ticker.C:
			cm.checkAndReload()
		case <-closeCh:
			return
		}
	}
}

// checkAndReload 检查配置文件是否变化，如果变化则重新加载
func (cm *ConfigManager) checkAndReload() {
	cm.mutex.RLock()
	configPath := cm.configPath
	lastModified := cm.lastModified
	cm.mutex.RUnlock()

	if configPath == "" {
		return
	}

	// 检查文件是否存在
	info, err := os.Stat(configPath)
	if err != nil {
		return
	}

	// 检查文件是否被修改
	if !info.ModTime().After(lastModified) {
		return
	}

	// 重新加载配置
	cm.reloadConfig()
}

// reloadConfig 重新加载配置（带回滚保护）
func (cm *ConfigManager) reloadConfig() {
	cm.mutex.Lock()
	defer cm.mutex.Unlock()

	// 保存当前配置作为回滚备份
	previousConfig := cm.config

	// 创建默认配置
	cfg := defaultConfig()

	// 从文件加载配置
	file, err := os.ReadFile(cm.configPath)
	if err != nil {
		logging.DefaultLogger.Error("重新读取配置文件失败: %s, 错误: %v", cm.configPath, err)
		return
	}

	if err := yaml.Unmarshal(file, cfg); err != nil {
		logging.DefaultLogger.Error("重新读取配置文件失败: %s, 错误: %v", cm.configPath, err)
		return
	}

	// 替换配置中的环境变量占位符
	replaceConfigEnvVars(cfg)

	// 从环境变量加载配置，覆盖文件配置
	loadFromEnv(cfg)

	// 验证配置
	if err := cm.ValidateConfig(cfg); err != nil {
		logging.DefaultLogger.Error("配置验证失败，已回滚到上次配置: %v", err)
		// 回滚：保留原有配置不变
		return
	}

	// 保存修改时间
	info, err := os.Stat(cm.configPath)
	if err != nil {
		logging.DefaultLogger.Warn("无法获取配置文件修改时间: %s, 错误: %v", cm.configPath, err)
		cm.lastModified = time.Now()
	} else {
		cm.lastModified = info.ModTime()
	}

	// 更新配置
	cm.config = cfg

	// 通知所有配置变化处理函数
	for _, handler := range cm.handlers {
		go func(handler ConfigChangeHandler, config *Config) {
			defer func() {
				if r := recover(); r != nil {
					logging.DefaultLogger.Error("配置变化处理函数panic，回滚配置: %v", r)
					// 回滚配置
					cm.mutex.Lock()
					cm.config = previousConfig
					cm.mutex.Unlock()
				}
			}()
			handler(config)
		}(handler, cfg) // 异步调用，避免阻塞
	}

	logging.DefaultLogger.Info("配置文件已重新加载: %s", cm.configPath)
}
