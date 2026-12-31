package prerender

import (
	"os"
	"path/filepath"
	"strings"

	"prerender-shield/internal/config"
	"prerender-shield/internal/logging"
	)

// discoverURLCap 单次 URL 发现上限（对标 prerender.io Recache API 1000 条/次，
// 防超大 sitemap 一次性打满渲染池）
const discoverURLCap = 1000

// fetchSitemapFunc 可注入的 sitemap 抓取函数（测试替换，避免触外网）
var fetchSitemapFunc = FetchAndParseSitemap

// URLStore URL 集合存储接口（*redis.Client 满足；测试注入 mock）
type URLStore interface {
	GetURLs(siteID string) ([]string, error)
	AddURL(siteID, url string) error
}

// DiscoverURLs 聚合站点全部预热 URL 来源，去重后返回（上限 discoverURLCap）。
// 三源：
//  1. Redis site:{id}:urls 集合（zip 解压索引 / 手动 AddURL / 历史 sitemap 回填）
//  2. 配置的 Prerender.Preheat.SitemapURL（远程抓取含 index 递归，失败降级不阻塞其余来源）
//  3. 静态站点自动反向读取本地生成的 sitemap.xml（staticRoot 为空时跳过）
//
// 相对 route 形态与绝对 URL 形态均可（消费端 resolvePreheatURL 兼容两者）。
func DiscoverURLs(site *config.SiteConfig, redisClient URLStore, staticRoot string) []string {
	if site == nil {
		return nil
	}
	seen := make(map[string]struct{})
	urls := make([]string, 0, 64)
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		if len(urls) >= discoverURLCap {
			return
		}
		seen[u] = struct{}{}
		urls = append(urls, u)
	}

	// 来源 1：Redis URL 集合
	if redisClient != nil {
		if existing, err := redisClient.GetURLs(site.ID); err == nil {
			for _, u := range existing {
				add(u)
			}
		}
	}

	// 来源 2：配置的 sitemap URL（远程）
	if sitemapURL := strings.TrimSpace(site.Prerender.Preheat.SitemapURL); sitemapURL != "" {
		fetchRemoteSitemap(sitemapURL, add)
	}

	// 来源 3：静态站点本机生成的 sitemap.xml（零网络：直读文件）
	if site.Mode == "static" && staticRoot != "" {
		fetchLocalSitemap(filepath.Join(staticRoot, site.ID, "sitemap.xml"), add)
	}

	return urls
}

// fetchRemoteSitemap 远程抓取解析 sitemap，失败仅记日志（预热不应因单一来源失败而中断）
func fetchRemoteSitemap(sitemapURL string, add func(string)) {
	defer func() { _ = recover() }()
	entries, err := fetchSitemapFunc(sitemapURL)
	if err != nil {
		logging.DefaultLogger.Warn("preheat sitemap discovery failed for %s: %v", sitemapURL, err)
		return
	}
	for _, e := range entries {
		add(e.Loc)
	}
}

// fetchLocalSitemap 直读本地 sitemap 文件并解析（静态站点反向预热来源）
func fetchLocalSitemap(path string, add func(string)) {
	data, err := os.ReadFile(path)
	if err != nil {
		return // 文件不存在属常态（未生成过 sitemap），静默
	}
	entries, err := ParseSitemap(data)
	if err != nil {
		logging.DefaultLogger.Warn("preheat local sitemap parse failed for %s: %v", path, err)
		return
	}
	for _, e := range entries {
		add(e.Loc)
	}
}

// BackfillURLs 将发现结果回写 Redis 集合（SADD 幂等，下次预热免解析）
func BackfillURLs(siteID string, urls []string, redisClient URLStore) {
	if redisClient == nil || len(urls) == 0 {
		return
	}
	for _, u := range urls {
		if err := redisClient.AddURL(siteID, u); err != nil {
			logging.DefaultLogger.Warn("preheat url backfill failed for site %s: %v", siteID, err)
			return
		}
	}
}

// DiscoverAndBackfill 发现 + 回写组合；返回 URL 列表
func DiscoverAndBackfill(site *config.SiteConfig, redisClient URLStore, staticRoot string) []string {
	urls := DiscoverURLs(site, redisClient, staticRoot)
	BackfillURLs(site.ID, urls, redisClient)
	if len(urls) == 0 {
		logging.DefaultLogger.Info("preheat URL discovery found 0 URLs for site %s", site.ID)
	} else {
		logging.DefaultLogger.Info("preheat URL discovery found %d URLs for site %s", len(urls), site.ID)
	}
	return urls
}

// SiteByID 在配置中查找站点
func SiteByID(sites []config.SiteConfig, id string) *config.SiteConfig {
	for i := range sites {
		if sites[i].ID == id {
			return &sites[i]
		}
	}
	return nil
}
