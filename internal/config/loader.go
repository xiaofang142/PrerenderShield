package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"prerender-shield/internal/logging"
)

func LoadConfig(configPath string) (*Config, error) {
	manager := GetInstance()
	manager.mutex.Lock()
	defer manager.mutex.Unlock()

	// 创建默认配置
	cfg := defaultConfig()

	// 获取应用程序二进制文件的位置
	exePath, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("无法获取应用程序路径: %v", err)
	}
	// 获取二进制文件所在目录
	appDir := filepath.Dir(exePath)

	// 如果是在 go run 模式下运行（可执行文件在临时目录），使用当前工作目录
	// 这确保了在开发环境下重启后静态资源路径不变
	var wd string
	if wd, err = os.Getwd(); err != nil {
		wd = appDir
	}

	if strings.Contains(exePath, "/var/folders") || strings.Contains(exePath, "/tmp") || strings.Contains(exePath, "T\\go-build") {
		appDir = wd
	}

	// 如果没有指定配置文件路径，尝试从默认位置加载
	if configPath == "" {
		// 尝试从项目根目录下的configs/config.yml加载
		projectConfigPath := filepath.Join(wd, "configs", "config.yml")
		if _, err := os.Stat(projectConfigPath); err == nil {
			configPath = projectConfigPath
		} else {
			// 尝试从当前目录下的config.yml加载
			localConfigPath := filepath.Join(".", "config.yml")
			if _, err := os.Stat(localConfigPath); err == nil {
				configPath = localConfigPath
			} else {
				// 尝试从应用程序所在目录下的config.yml加载
				appConfigPath := filepath.Join(appDir, "config.yml")
				if _, err := os.Stat(appConfigPath); err == nil {
					configPath = appConfigPath
				} else {
					// 尝试从应用程序所在目录下的config/config.yml加载
					appConfigDirPath := filepath.Join(appDir, "config", "config.yml")
					if _, err := os.Stat(appConfigDirPath); err == nil {
						configPath = appConfigDirPath
					}
				}
			}
		}
	}

	// 如果找到配置文件路径，从文件加载配置
	if configPath != "" {
		// 检查配置文件是否存在
		if _, err := os.Stat(configPath); os.IsNotExist(err) {
			return nil, fmt.Errorf("配置文件不存在: %s", configPath)
		}

		file, err := os.ReadFile(configPath)
		if err != nil {
			return nil, fmt.Errorf("读取配置文件失败: %s, 错误: %v", configPath, err)
		}

		if err := yaml.Unmarshal(file, cfg); err != nil {
			return nil, fmt.Errorf("解析配置文件失败: %s, 错误: %v", configPath, err)
		}

		// 替换配置中的环境变量占位符
		replaceConfigEnvVars(cfg)

		// 保存配置文件路径和修改时间
		manager.configPath = configPath
		info, err := os.Stat(configPath)
		if err != nil {
			logging.DefaultLogger.Info("无法获取配置文件修改时间: %s, 错误: %v\n", configPath, err)
			manager.lastModified = time.Now()
		} else {
			manager.lastModified = info.ModTime()
		}
	}

	// 从环境变量加载配置，覆盖文件配置
	loadFromEnv(cfg)

	// 确保所有目录路径都是绝对路径
	// 处理静态目录
	if !filepath.IsAbs(cfg.Dirs.StaticDir) {
		// 检查路径是否已经包含"bin/"，如果包含则直接使用简单的相对路径
		if strings.HasPrefix(cfg.Dirs.StaticDir, "bin/") {
			// 如果路径是bin/darwin-arm64/static，直接使用static
			cfg.Dirs.StaticDir = filepath.Join(wd, "static")
		} else {
			cfg.Dirs.StaticDir = filepath.Join(wd, cfg.Dirs.StaticDir)
		}
	}

	// 处理数据目录
	if !filepath.IsAbs(cfg.Dirs.DataDir) {
		// 检查路径是否已经包含"bin/"，如果包含则直接使用简单的相对路径
		if strings.HasPrefix(cfg.Dirs.DataDir, "bin/") {
			// 如果路径是bin/darwin-arm64/data，直接使用data
			cfg.Dirs.DataDir = filepath.Join(wd, "data")
		} else {
			cfg.Dirs.DataDir = filepath.Join(wd, cfg.Dirs.DataDir)
		}
	}

	// 处理证书目录
	if !filepath.IsAbs(cfg.Dirs.CertsDir) {
		// 检查路径是否已经包含"bin/"，如果包含则直接使用简单的相对路径
		if strings.HasPrefix(cfg.Dirs.CertsDir, "bin/") {
			// 如果路径是bin/darwin-arm64/certs，直接使用certs
			cfg.Dirs.CertsDir = filepath.Join(wd, "certs")
		} else {
			cfg.Dirs.CertsDir = filepath.Join(wd, cfg.Dirs.CertsDir)
		}
	}

	// 处理管理控制台静态目录
	if !filepath.IsAbs(cfg.Dirs.AdminStaticDir) {
		// 如果配置的是相对路径 ./web，则转换为 bin/web
		if cfg.Dirs.AdminStaticDir == "./web" {
			// 检查当前目录是否已经是bin目录
			if filepath.Base(appDir) == "bin" {
				// 如果当前目录是bin目录，直接使用web子目录
				cfg.Dirs.AdminStaticDir = filepath.Join(appDir, "web")
			} else {
				// 否则使用bin/web目录
				cfg.Dirs.AdminStaticDir = filepath.Join(appDir, "bin", "web")
			}
		} else {
			// 否则使用原来的逻辑
			cfg.Dirs.AdminStaticDir = filepath.Join(wd, cfg.Dirs.AdminStaticDir)
		}
	}

	// 创建必要的目录
	for _, dir := range []string{cfg.Dirs.DataDir, cfg.Dirs.StaticDir, cfg.Dirs.CertsDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("无法创建目录: %s, 错误: %v", dir, err)
		}
	}

	// 校验并应用默认值（如 prerender.timeout 未配置时补 30s）。
	// 此前校验器从未被调用，用户省略字段会以零值流入运行时造成隐性故障
	if err := manager.ValidateConfig(cfg); err != nil {
		return nil, fmt.Errorf("配置校验失败: %w", err)
	}

	// 更新配置
	manager.config = cfg

	return cfg, nil
}

// loadFromEnv 从环境变量加载配置，覆盖现有配置
func loadFromEnv(cfg *Config) {
	// 服务器配置
	cfg.Server.Address = getEnv("SERVER_ADDRESS", cfg.Server.Address)
	cfg.Server.APIPort = getEnvAsInt("SERVER_API_PORT", cfg.Server.APIPort)
	cfg.Server.ConsolePort = getEnvAsInt("SERVER_CONSOLE_PORT", cfg.Server.ConsolePort)
	cfg.Server.PublicAPIURL = getEnv("API_PUBLIC_URL", cfg.Server.PublicAPIURL)

	// 目录配置
	cfg.Dirs.DataDir = getEnv("DIRS_DATA_DIR", cfg.Dirs.DataDir)
	cfg.Dirs.StaticDir = getEnv("DIRS_STATIC_DIR", cfg.Dirs.StaticDir)
	cfg.Dirs.CertsDir = getEnv("DIRS_CERTS_DIR", cfg.Dirs.CertsDir)
	cfg.Dirs.AdminStaticDir = getEnv("DIRS_ADMIN_STATIC_DIR", cfg.Dirs.AdminStaticDir)

	// 缓存配置
	cfg.Cache.Type = getEnv("CACHE_TYPE", cfg.Cache.Type)

	// 支持细粒度的Redis环境变量
	redisHost := getEnv("REDIS_HOST", "")
	if redisHost != "" {
		redisPort := getEnv("REDIS_PORT", "6379")
		redisPassword := getEnv("REDIS_PASSWORD", "")
		redisDB := getEnv("REDIS_DB", "0")

		authPart := ""
		if redisPassword != "" {
			authPart = fmt.Sprintf(":%s@", redisPassword)
		}

		cfg.Cache.RedisURL = fmt.Sprintf("redis://%s%s:%s/%s", authPart, redisHost, redisPort, redisDB)
	} else {
		// 回退到 CACHE_REDIS_URL
		cfg.Cache.RedisURL = getEnv("CACHE_REDIS_URL", cfg.Cache.RedisURL)
	}

	cfg.Cache.MemorySize = getEnvAsInt("CACHE_MEMORY_SIZE", cfg.Cache.MemorySize)

	// 存储配置
	cfg.Storage.Type = getEnv("STORAGE_TYPE", cfg.Storage.Type)

	// 监控配置
	cfg.Monitoring.Enabled = getEnvAsBool("MONITORING_ENABLED", cfg.Monitoring.Enabled)
	cfg.Monitoring.PrometheusAddress = getEnv("MONITORING_PROMETHEUS_ADDRESS", cfg.Monitoring.PrometheusAddress)

	// 注意：站点配置主要通过 YAML 文件管理，环境变量加载暂不支持站点级配置
}

// getEnv 获取环境变量，如果不存在则返回默认值
func getEnv(key, defaultValue string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return defaultValue
}

// getEnvAsInt 获取环境变量并转换为整数，如果不存在或转换失败则返回默认值
func getEnvAsInt(key string, defaultValue int) int {
	if value, exists := os.LookupEnv(key); exists {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}

// getEnvAsBool 获取环境变量并转换为布尔值，如果不存在或转换失败则返回默认值
func getEnvAsBool(key string, defaultValue bool) bool {
	if value, exists := os.LookupEnv(key); exists {
		if boolValue, err := strconv.ParseBool(value); err == nil {
			return boolValue
		}
	}
	return defaultValue
}

// getEnvAsFloat 获取环境变量并转换为float64类型，如果不存在或转换失败则返回默认值
func getEnvAsFloat(key string, defaultValue float64) float64 {
	if value, exists := os.LookupEnv(key); exists {
		if floatValue, err := strconv.ParseFloat(value, 64); err == nil {
			return floatValue
		}
	}
	return defaultValue
}

// replaceEnvVars 替换字符串中的环境变量占位符
// 支持 `${VAR}` 和 `${VAR:-default}` 格式
func replaceEnvVars(s string) string {
	// 正则表达式匹配环境变量占位符
	pattern := regexp.MustCompile(`\$\{([^}:]+)(?::-([^}]+))?\}`)

	return pattern.ReplaceAllStringFunc(s, func(m string) string {
		// 提取环境变量名和默认值
		matches := pattern.FindStringSubmatch(m)
		if len(matches) < 2 {
			return m
		}

		key := matches[1]
		defaultValue := ""
		if len(matches) > 2 {
			defaultValue = matches[2]
		}

		// 查找环境变量
		if value, exists := os.LookupEnv(key); exists {
			return value
		}

		// 返回默认值
		return defaultValue
	})
}

// replaceConfigEnvVars 递归替换配置中的环境变量占位符
func replaceConfigEnvVars(cfg *Config) {
	// 替换服务器配置中的环境变量
	cfg.Server.PublicAPIURL = replaceEnvVars(cfg.Server.PublicAPIURL)

	// 替换目录配置中的环境变量
	cfg.Dirs.DataDir = replaceEnvVars(cfg.Dirs.DataDir)
	cfg.Dirs.StaticDir = replaceEnvVars(cfg.Dirs.StaticDir)
	cfg.Dirs.CertsDir = replaceEnvVars(cfg.Dirs.CertsDir)
	cfg.Dirs.AdminStaticDir = replaceEnvVars(cfg.Dirs.AdminStaticDir)

	// 替换缓存配置中的环境变量
	cfg.Cache.RedisURL = replaceEnvVars(cfg.Cache.RedisURL)
	cfg.Cache.RedisPassword = replaceEnvVars(cfg.Cache.RedisPassword)

	// 替换应用配置中的环境变量
	cfg.App.Version = replaceEnvVars(cfg.App.Version)
	cfg.App.OfficialURL = replaceEnvVars(cfg.App.OfficialURL)

	// 替换站点配置中的环境变量
	for i := range cfg.Sites {
		site := &cfg.Sites[i]
		site.Name = replaceEnvVars(site.Name)

		// 替换域名列表中的环境变量
		for j := range site.Domains {
			site.Domains[j] = replaceEnvVars(site.Domains[j])
		}

		// 替换代理配置中的环境变量
		site.Proxy.TargetURL = replaceEnvVars(site.Proxy.TargetURL)

		// 替换重定向配置中的环境变量
		site.Redirect.TargetURL = replaceEnvVars(site.Redirect.TargetURL)

		// 替换防火墙配置中的环境变量
		site.Firewall.RulesPath = replaceEnvVars(site.Firewall.RulesPath)
		site.Firewall.ActionConfig.BlockMessage = replaceEnvVars(site.Firewall.ActionConfig.BlockMessage)

		// 替换渲染预热配置中的环境变量
		site.Prerender.Preheat.SitemapURL = replaceEnvVars(site.Prerender.Preheat.SitemapURL)
		site.Prerender.Push.BaiduAPI = replaceEnvVars(site.Prerender.Push.BaiduAPI)
		site.Prerender.Push.BaiduToken = replaceEnvVars(site.Prerender.Push.BaiduToken)
		site.Prerender.Push.BingAPI = replaceEnvVars(site.Prerender.Push.BingAPI)
		site.Prerender.Push.BingToken = replaceEnvVars(site.Prerender.Push.BingToken)
		site.Prerender.Push.PushDomain = replaceEnvVars(site.Prerender.Push.PushDomain)

		// 替换爬虫协议头中的环境变量
		for j := range site.Prerender.CrawlerHeaders {
			site.Prerender.CrawlerHeaders[j] = replaceEnvVars(site.Prerender.CrawlerHeaders[j])
		}

		// 替换路由规则中的环境变量
		for j := range site.Routing.Rules {
			rule := &site.Routing.Rules[j]
			rule.Pattern = replaceEnvVars(rule.Pattern)
			rule.Action = replaceEnvVars(rule.Action)
		}
	}
}

func ensureAbsolutePaths(cfg *Config, wd, appDir string) {
	if !filepath.IsAbs(cfg.Dirs.StaticDir) {
		cfg.Dirs.StaticDir = resolvePath(cfg.Dirs.StaticDir, wd, appDir, "static")
	}

	if !filepath.IsAbs(cfg.Dirs.DataDir) {
		cfg.Dirs.DataDir = resolvePath(cfg.Dirs.DataDir, wd, appDir, "data")
	}

	if !filepath.IsAbs(cfg.Dirs.CertsDir) {
		cfg.Dirs.CertsDir = resolvePath(cfg.Dirs.CertsDir, wd, appDir, "certs")
	}

	if !filepath.IsAbs(cfg.Dirs.AdminStaticDir) {
		if cfg.Dirs.AdminStaticDir == "./web" {
			if filepath.Base(appDir) == "bin" {
				cfg.Dirs.AdminStaticDir = filepath.Join(appDir, "web")
			} else {
				cfg.Dirs.AdminStaticDir = filepath.Join(appDir, "bin", "web")
			}
		} else {
			cfg.Dirs.AdminStaticDir = filepath.Join(wd, cfg.Dirs.AdminStaticDir)
		}
	}
}

func resolvePath(path, wd, appDir, defaultDir string) string {
	if strings.HasPrefix(path, "bin/") {
		return filepath.Join(wd, defaultDir)
	}
	return filepath.Join(wd, path)
}
