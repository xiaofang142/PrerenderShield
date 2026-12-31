package config

import (
	"fmt"
	"regexp"
	"time"

	"prerender-shield/internal/logging"
)

func (cm *ConfigManager) ValidateConfig(config *Config) error {
	var errs []error
	warnings := make([]string, 0)

	warnings = cm.validateGlobalConfig(config, &errs, warnings)
	warnings = cm.validateSiteConfigs(config, warnings)

	for _, w := range warnings {
		logging.DefaultLogger.Info("[WARN] %s\n", w)
	}
	if len(errs) > 0 {
		return fmt.Errorf("configuration validation failed: %v", errs)
	}
	return nil
}

func (cm *ConfigManager) validateGlobalConfig(config *Config, errs *[]error, warnings []string) []string {
	warnings = cm.validateServerConfig(config, errs, warnings)
	warnings = cm.validateDirsConfig(config, warnings)
	warnings = cm.validateCacheConfig(config, warnings)
	warnings = cm.validateStorageConfig(config, warnings)
	warnings = cm.validateMonitoringConfig(config, warnings)
	warnings = cm.validateAppConfig(config, warnings)
	return warnings
}

func (cm *ConfigManager) validateServerConfig(config *Config, errs *[]error, warnings []string) []string {
	if config.Server.Address == "" {
		config.Server.Address = "0.0.0.0"
		warnings = append(warnings, "Server address is empty, using default: 0.0.0.0")
	}
	if config.Server.APIPort <= 0 || config.Server.APIPort > 65535 {
		*errs = append(*errs, fmt.Errorf("invalid API port: %d, must be between 1 and 65535", config.Server.APIPort))
	}
	if config.Server.ConsolePort <= 0 || config.Server.ConsolePort > 65535 {
		*errs = append(*errs, fmt.Errorf("invalid Console port: %d, must be between 1 and 65535", config.Server.ConsolePort))
	}
	if config.Server.PublicAPIURL == "" {
		config.Server.PublicAPIURL = fmt.Sprintf("http://%s:%d", config.Server.Address, config.Server.APIPort)
		warnings = append(warnings, "Public API URL is empty, using default")
	}
	return warnings
}

func (cm *ConfigManager) validateDirsConfig(config *Config, warnings []string) []string {
	if config.Dirs.DataDir == "" {
		config.Dirs.DataDir = "./data"
		warnings = append(warnings, "Data directory is empty, using default: ./data")
	}
	if config.Dirs.StaticDir == "" {
		config.Dirs.StaticDir = "./static"
		warnings = append(warnings, "Static directory is empty, using default: ./static")
	}
	if config.Dirs.CertsDir == "" {
		config.Dirs.CertsDir = "./certs"
		warnings = append(warnings, "Certs directory is empty, using default: ./certs")
	}
	if config.Dirs.AdminStaticDir == "" {
		config.Dirs.AdminStaticDir = "./web"
		warnings = append(warnings, "Admin static directory is empty, using default: ./web")
	}
	return warnings
}

func (cm *ConfigManager) validateCacheConfig(config *Config, warnings []string) []string {
	validCacheTypes := map[string]bool{"memory": true, "redis": true}
	if !validCacheTypes[config.Cache.Type] {
		config.Cache.Type = "memory"
		warnings = append(warnings, fmt.Sprintf("Invalid cache type '%s', using default: memory", config.Cache.Type))
	}
	if config.Cache.Type == "redis" && config.Cache.RedisURL == "" {
		config.Cache.RedisURL = "localhost:6379"
		warnings = append(warnings, "Redis URL is empty, using default: localhost:6379")
	}
	if config.Cache.MemorySize <= 0 {
		config.Cache.MemorySize = 1000
		warnings = append(warnings, "Memory size is invalid, using default: 1000")
	}
	if config.Cache.RedisPool.MaxActive <= 0 {
		config.Cache.RedisPool.MaxActive = 20
		warnings = append(warnings, "Redis pool max_active is invalid, using default: 20")
	}
	if config.Cache.RedisPool.MaxIdle <= 0 {
		config.Cache.RedisPool.MaxIdle = 10
		warnings = append(warnings, "Redis pool max_idle is invalid, using default: 10")
	}
	if config.Cache.RedisPool.IdleTimeout <= 0 {
		config.Cache.RedisPool.IdleTimeout = 5 * time.Minute
		warnings = append(warnings, "Redis pool idle_timeout is invalid, using default")
	}
	if config.Cache.RedisPool.PoolTimeout <= 0 {
		config.Cache.RedisPool.PoolTimeout = 30 * time.Second
		warnings = append(warnings, "Redis pool pool_timeout is invalid, using default")
	}
	return warnings
}

func (cm *ConfigManager) validateStorageConfig(config *Config, warnings []string) []string {
	validStorageTypes := map[string]bool{"redis": true, "memory": true}
	if !validStorageTypes[config.Storage.Type] {
		config.Storage.Type = "redis"
		warnings = append(warnings, fmt.Sprintf("Invalid storage type '%s', using default: redis", config.Storage.Type))
	}
	return warnings
}

func (cm *ConfigManager) validateMonitoringConfig(config *Config, warnings []string) []string {
	if config.Monitoring.PrometheusAddress == "" {
		config.Monitoring.PrometheusAddress = ":9090"
		warnings = append(warnings, "Prometheus address is empty, using default: :9090")
	}
	return warnings
}

func (cm *ConfigManager) validateAppConfig(config *Config, warnings []string) []string {
	if config.App.Version == "" {
		config.App.Version = "1.0.0"
		warnings = append(warnings, "App version is empty, using default: 1.0.0")
	}
	return warnings
}

func (cm *ConfigManager) validateSiteConfigs(config *Config, warnings []string) []string {
	for i, site := range config.Sites {
		if site.ID == "" {
			warnings = append(warnings, fmt.Sprintf("Site[%d]: missing site ID", i))
			continue
		}
		if site.Name == "" {
			warnings = append(warnings, fmt.Sprintf("Site %s: missing site name", site.ID))
		}
		if len(site.Domains) == 0 {
			warnings = append(warnings, fmt.Sprintf("Site %s: no domains configured", site.ID))
		}
		for _, domain := range site.Domains {
			if domain == "" {
				warnings = append(warnings, fmt.Sprintf("Site %s: empty domain entry", site.ID))
			}
		}
		if site.Port <= 0 || site.Port > 65535 {
			warnings = append(warnings, fmt.Sprintf("Site %s: invalid port %d", site.ID, site.Port))
		}
		validModes := map[string]bool{"proxy": true, "static": true, "redirect": true}
		if !validModes[site.Mode] {
			warnings = append(warnings, fmt.Sprintf("Site %s: invalid mode '%s'", site.ID, site.Mode))
		}

		warnings = cm.validateSiteModeConfig(site, i, warnings)
		warnings = cm.validatePrerenderConfig(&config.Sites[i], warnings)
		warnings = cm.validateFirewallConfig(site, warnings)
		warnings = cm.validateRoutingConfig(site, warnings)
		warnings = cm.validateFileIntegrityConfig(site, warnings)
	}
	return warnings
}

func (cm *ConfigManager) validateSiteModeConfig(site SiteConfig, i int, warnings []string) []string {
	switch site.Mode {
	case "proxy":
		if site.Proxy.TargetURL == "" {
			return warnings
		}
	case "redirect":
		if site.Redirect.TargetURL == "" {
			return warnings
		}
		if site.Redirect.StatusCode < 300 || site.Redirect.StatusCode >= 400 {
			warnings = append(warnings, fmt.Sprintf("Site %s has invalid redirect status code %d, using default: 301", site.ID, site.Redirect.StatusCode))
			site.Redirect.StatusCode = 301
		}
	}
	return warnings
}

func (cm *ConfigManager) validatePrerenderConfig(site *SiteConfig, warnings []string) []string {
	if !site.Prerender.Enabled {
		return warnings
	}
	if site.Prerender.PoolSize < 1 {
		site.Prerender.PoolSize = 5
	}
	if site.Prerender.MinPoolSize < 0 {
		site.Prerender.MinPoolSize = 2
	}
	if site.Prerender.MaxPoolSize < site.Prerender.PoolSize {
		site.Prerender.MaxPoolSize = 20
	}
	if site.Prerender.Timeout <= 0 {
		site.Prerender.Timeout = 30
	}
	if site.Prerender.CacheTTL <= 0 {
		site.Prerender.CacheTTL = 3600
	}
	// 渲染名单：数量与长度上限防误配；正则合法性在站点保存入口强校验（compile 失败拒绝）
	if len(site.Prerender.IncludePatterns) > 50 || len(site.Prerender.ExcludePatterns) > 50 {
		warnings = append(warnings, fmt.Sprintf("site %s: prerender include/exclude patterns 上限各 50 条", site.ID))
	}
	// TTL 分级规则校验（非法整组在站点保存入口拒绝，此处兜底告警）
	if errs := ValidateTTLRules(site.Prerender.TTLRules); len(errs) > 0 {
		for _, e := range errs {
			warnings = append(warnings, fmt.Sprintf("site %s: %s", site.ID, e))
		}
	}
	for _, p := range append(append([]string{}, site.Prerender.IncludePatterns...), site.Prerender.ExcludePatterns...) {
		if len(p) > 200 {
			warnings = append(warnings, fmt.Sprintf("site %s: prerender pattern 超长(>200): %s", site.ID, p))
			continue
		}
		if _, err := regexp.Compile(p); err != nil {
			warnings = append(warnings, fmt.Sprintf("site %s: 非法正则 %q: %v", site.ID, p, err))
		}
	}
	if site.Prerender.MaxConcurrency < 0 || site.Prerender.MaxConcurrency > 100 {
		site.Prerender.MaxConcurrency = 0
	}
	validPolicies := map[string]bool{"render": true, "cache_only": true, "passthrough": true}
	for cat, pol := range site.Prerender.CategoryPolicy {
		switch cat {
		case "search", "social", "ai", "generic":
		default:
			warnings = append(warnings, fmt.Sprintf("site %s: 未知爬虫分类 %q（可选 search/social/ai/generic）", site.ID, cat))
		}
		if !validPolicies[pol] {
			warnings = append(warnings, fmt.Sprintf("site %s: 分类 %q 策略非法 %q（可选 render/cache_only/passthrough）", site.ID, cat, pol))
		}
	}
	if site.Prerender.IdleTimeout <= 0 {
		site.Prerender.IdleTimeout = 300
	}
	if site.Prerender.ScalingInterval <= 0 {
		site.Prerender.ScalingInterval = 60
	}
	if site.Prerender.Preheat.Enabled {
		if site.Prerender.Preheat.MaxDepth <= 0 {
			site.Prerender.Preheat.MaxDepth = 3
		}
		if site.Prerender.Preheat.Concurrency <= 0 {
			site.Prerender.Preheat.Concurrency = 5
		}
	}
	return warnings
}

func (cm *ConfigManager) validateFirewallConfig(site SiteConfig, warnings []string) []string {
	if !site.Firewall.Enabled {
		return warnings
	}
	if site.Firewall.RulesPath == "" {
		warnings = append(warnings, fmt.Sprintf("Site %s firewall rules path is empty, using default: ./rules", site.ID))
		site.Firewall.RulesPath = "./rules"
	}
	validActions := map[string]bool{"block": true, "allow": true}
	if !validActions[site.Firewall.ActionConfig.DefaultAction] {
		warnings = append(warnings, fmt.Sprintf("Site %s firewall action is invalid, using default: block", site.ID))
		site.Firewall.ActionConfig.DefaultAction = "block"
	}
	if site.Firewall.ActionConfig.BlockMessage == "" {
		site.Firewall.ActionConfig.BlockMessage = "Request blocked by firewall"
	}
	if site.Firewall.RateLimitConfig.Enabled {
		if site.Firewall.RateLimitConfig.Requests <= 0 {
			warnings = append(warnings, fmt.Sprintf("Site %s rate limit requests is invalid, using default: 100", site.ID))
			site.Firewall.RateLimitConfig.Requests = 100
		}
		if site.Firewall.RateLimitConfig.Window <= 0 {
			warnings = append(warnings, fmt.Sprintf("Site %s rate limit window is invalid, using default: 60", site.ID))
			site.Firewall.RateLimitConfig.Window = 60
		}
		if site.Firewall.RateLimitConfig.BanTime <= 0 {
			warnings = append(warnings, fmt.Sprintf("Site %s rate limit ban time is invalid, using default: 3600", site.ID))
			site.Firewall.RateLimitConfig.BanTime = 3600
		}
	}
	return warnings
}

func (cm *ConfigManager) validateRoutingConfig(site SiteConfig, warnings []string) []string {
	for _, rule := range site.Routing.Rules {
		if rule.ID == "" || rule.Pattern == "" || rule.Action == "" {
			break
		}
	}
	return warnings
}

func (cm *ConfigManager) validateFileIntegrityConfig(site SiteConfig, warnings []string) []string {
	if !site.FileIntegrityConfig.Enabled {
		return warnings
	}
	if site.FileIntegrityConfig.CheckInterval <= 0 {
		warnings = append(warnings, fmt.Sprintf("Site %s file integrity check interval is invalid, using default: 300", site.ID))
		site.FileIntegrityConfig.CheckInterval = 300
	}
	validHashAlgorithms := map[string]bool{"md5": true, "sha256": true}
	if !validHashAlgorithms[site.FileIntegrityConfig.HashAlgorithm] {
		warnings = append(warnings, fmt.Sprintf("Site %s hash algorithm is invalid, using default: sha256", site.ID))
		site.FileIntegrityConfig.HashAlgorithm = "sha256"
	}
	return warnings
}
