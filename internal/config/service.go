package config

import (
	"sync"
	"time"
)

// Service 配置服务接口
type Service interface {
	GetConfig() *Config
	ReloadConfig() error
	RegisterChangeHandler(handler ConfigChangeHandler)
	StopWatching()
}

// ConfigService 配置服务实现
type ConfigService struct {
	config     *Config
	configPath string
	handlers   []ConfigChangeHandler
	mu         sync.RWMutex
	stopChan   chan struct{}
	stopped    bool
}

// NewConfigService 创建配置服务
func NewConfigService() *ConfigService {
	return &ConfigService{
		handlers: make([]ConfigChangeHandler, 0),
		stopChan: make(chan struct{}),
	}
}

// startWatchingLocked 重置停止标记（供可重复 Start/Stop 周期）

// LoadConfig 加载配置
func (s *ConfigService) LoadConfig(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg, err := LoadConfig(path)
	if err != nil {
		return err
	}

	s.config = cfg
	s.configPath = path
	return nil
}

// GetConfig 获取配置
func (s *ConfigService) GetConfig() *Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config
}

// ReloadConfig 重新加载配置
func (s *ConfigService) ReloadConfig() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	newCfg, err := LoadConfig(s.configPath)
	if err != nil {
		return err
	}

	oldCfg := s.config
	s.config = newCfg

	// 通知所有处理函数
	for _, handler := range s.handlers {
		go handler(newCfg)
	}

	_ = oldCfg // 可以用于回滚
	return nil
}

// RegisterChangeHandler 注册配置变化处理函数
func (s *ConfigService) RegisterChangeHandler(handler ConfigChangeHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers = append(s.handlers, handler)
}

// StartWatching 启动配置监控
func (s *ConfigService) StartWatching(interval time.Duration) {
	s.mu.Lock()
	if s.stopped {
		s.stopChan = make(chan struct{})
		s.stopped = false
	}
	s.mu.Unlock()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				_ = s.ReloadConfig()
			case <-s.stopChan:
				return
			}
		}
	}()
}

// StopWatching 停止配置监控
func (s *ConfigService) StopWatching() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.stopped = true
	close(s.stopChan)
}
