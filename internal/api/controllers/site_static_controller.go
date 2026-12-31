package controllers

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"

	"prerender-shield/internal/config"
	"prerender-shield/internal/logging"
	"prerender-shield/internal/seo"
	"prerender-shield/internal/utils"
)

// GetStaticFiles 获取静态资源文件列表
func (c *SitesController) GetStaticFiles(ctx *gin.Context) {
	id := ctx.Param("id")
	path := ctx.Query("path")

	if c.configManager == nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Configuration manager not initialized"})
		return
	}
	currentConfig := c.configManager.GetConfig()

	site := findSiteByID(currentConfig.Sites, id)
	if site == nil {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "Site not found"})
		return
	}

	siteStaticDir := filepath.Join(c.cfg.current().Dirs.StaticDir, site.ID)
	filePath := filepath.Join(siteStaticDir, path)

	fileInfo, err := os.Stat(filePath)
	if os.IsNotExist(err) {
		if strings.HasSuffix(path, "/") {
			ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": []gin.H{}})
			return
		}
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "File not found"})
		return
	}

	if !fileInfo.IsDir() {
		ctx.File(filePath)
		return
	}

	files, err := os.ReadDir(filePath)
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to read directory"})
		return
	}

	var fileList []gin.H
	for _, file := range files {
		fInfo, _ := file.Info()
		fp := "/" + file.Name()
		if path != "" && path != "/" {
			fp = filepath.Join(path, file.Name())
		}
		fileList = append(fileList, gin.H{
			"key":   file.Name(),
			"name":  file.Name(),
			"type":  map[bool]string{true: "dir"}[file.IsDir()],
			"size":  fInfo.Size(),
			"isDir": file.IsDir(),
			"path":  fp,
		})
	}
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "success", "data": fileList})
}

// UploadStaticFile 上传静态资源文件
func (c *SitesController) UploadStaticFile(ctx *gin.Context) {
	id := ctx.Param("id")
	path := ctx.PostForm("path")

	site, errMsg, code := c.resolveSite(id)
	if errMsg != "" {
		ctx.JSON(code, gin.H{"code": code, "message": errMsg})
		return
	}

	siteStaticDir := filepath.Join(c.cfg.current().Dirs.StaticDir, site.ID)

	file, err := ctx.FormFile("file")
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "Failed to get file"})
		return
	}

	filePath := filepath.Join(siteStaticDir, path, file.Filename)
	if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to create directory"})
		return
	}
	if err := ctx.SaveUploadedFile(file, filePath); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to save file"})
		return
	}
	c.clearSiteRenderCache(site)
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "File uploaded successfully"})
}

// ExtractFile 解压ZIP文件
func (c *SitesController) ExtractFile(ctx *gin.Context) {
	id := ctx.Param("id")
	fileName := ctx.PostForm("filename")
	path := ctx.PostForm("path")

	site, errMsg, code := c.resolveSite(id)
	if errMsg != "" {
		ctx.JSON(code, gin.H{"code": code, "message": errMsg})
		return
	}

	siteStaticDir := filepath.Join(c.cfg.current().Dirs.StaticDir, site.ID)
	cleanPath := strings.TrimPrefix(path, "/")
	if cleanPath == "" {
		cleanPath = "."
	}
	filePath := filepath.Join(siteStaticDir, cleanPath, fileName)

	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		ctx.JSON(http.StatusNotFound, gin.H{"code": 404, "message": "File not found"})
		return
	}
	if !strings.HasSuffix(strings.ToLower(fileName), ".zip") {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "Only ZIP files are supported"})
		return
	}

	destDir := filepath.Join(siteStaticDir, cleanPath)
	// 注：能走到此处说明 os.Stat(filePath) 已确认文件存在，其父目录 destDir 必然已存在，
	// MkdirAll 对已存在目录恒返回 nil，错误分支不可达，已删除
	if err := utils.ExtractZIP(filePath, destDir); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to extract ZIP"})
		return
	}

	c.indexExtractedFiles(site, destDir)
	c.clearSiteRenderCache(site)
	c.regenerateSiteSitemap(site)
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "File extracted successfully"})
}

// regenerateSiteSitemap 静态内容变更后即时重生成该站点的 sitemap.xml，
// 保持"URL 集合/sitemap/预热来源"三者同步（否则预热反向读取的是陈旧 sitemap）
func (c *SitesController) regenerateSiteSitemap(site *config.SiteConfig) {
	if site.Mode != "static" || c.configManager == nil {
		return
	}
	cfg := c.cfg.current()
	if cfg == nil {
		return
	}
	results := seo.GenerateForAllSites(cfg.Dirs.StaticDir, []config.SiteConfig{*site}, cfg.SEO.Sitemap)
	if len(results) > 0 && results[0].URLCount > 0 {
		logging.DefaultLogger.Info("sitemap regenerated after static change: site=%s urls=%d", site.ID, results[0].URLCount)
	}
}

// DeleteStaticFile 删除静态资源文件
func (c *SitesController) DeleteStaticFile(ctx *gin.Context) {
	id := ctx.Param("id")
	path := ctx.Query("path")

	site, errMsg, code := c.resolveSite(id)
	if errMsg != "" {
		ctx.JSON(code, gin.H{"code": code, "message": errMsg})
		return
	}

	siteStaticDir := filepath.Join(c.cfg.current().Dirs.StaticDir, site.ID)

	cleanPath := filepath.Clean(path)
	if strings.Contains(cleanPath, "..") {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "Invalid path"})
		return
	}

	// 注：Clean 后已排除任何 ".."（父目录穿越必然产生 ".." 子串），且 Join 后路径必为
	// siteStaticDir 的子路径，下方前缀二次校验永真，属死分支，移除
	filePath := filepath.Join(siteStaticDir, cleanPath)

	if err := os.RemoveAll(filePath); err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "Failed to delete file"})
		return
	}
	c.clearSiteRenderCache(site)
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "File deleted successfully"})
}

// BatchDeleteStaticFiles 批量删除静态资源文件
func (c *SitesController) BatchDeleteStaticFiles(ctx *gin.Context) {
	id := ctx.Param("id")
	var req struct {
		Paths []string `json:"paths" binding:"required"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"code": 400, "message": "Invalid request"})
		return
	}

	site, errMsg, code := c.resolveSite(id)
	if errMsg != "" {
		ctx.JSON(code, gin.H{"code": code, "message": errMsg})
		return
	}

	siteStaticDir := filepath.Join(c.cfg.current().Dirs.StaticDir, site.ID)
	var failedPaths []string
	deletedCount := 0

	for _, p := range req.Paths {
		relPath := strings.TrimPrefix(filepath.Clean(p), "/")
		if strings.Contains(relPath, "..") {
			failedPaths = append(failedPaths, p)
			continue
		}
		// 注：Clean 后排除 ".."，且去除前导 "/" 后 Join 结果必位于 siteStaticDir 之内，
		// 前缀二次校验永真，属死分支，移除
		fp := filepath.Join(siteStaticDir, relPath)
		if err := os.RemoveAll(fp); err != nil && !os.IsNotExist(err) {
			failedPaths = append(failedPaths, p)
		} else {
			deletedCount++
		}
	}

	if len(failedPaths) > 0 {
		ctx.JSON(http.StatusPartialContent, gin.H{"code": 206, "message": "Some files failed", "data": gin.H{"deleted": deletedCount, "failed": failedPaths}})
		return
	}
	c.clearSiteRenderCache(site)
	ctx.JSON(http.StatusOK, gin.H{"code": 200, "message": "Files deleted successfully", "data": gin.H{"deleted": deletedCount}})
}

// clearSiteRenderCache 在站点静态内容变更后失效其爬虫渲染缓存，避免爬虫命中陈旧旧值。
func (c *SitesController) clearSiteRenderCache(site *config.SiteConfig) {
	if c.redisClient == nil || site == nil {
		return
	}
	if err := c.redisClient.ClearSiteCache(site.ID); err != nil {
		logging.DefaultLogger.Warn("Failed to clear render cache for site %s after static change: %v", site.ID, err)
	}
}

// resolveSite 查找站点，复用代码
func (c *SitesController) resolveSite(id string) (*config.SiteConfig, string, int) {
	if c.configManager == nil {
		return nil, "Configuration manager not initialized", http.StatusInternalServerError
	}
	currentConfig := c.configManager.GetConfig()
	site := findSiteByID(currentConfig.Sites, id)
	if site == nil {
		return nil, "Site not found", http.StatusNotFound
	}
	return site, "", 0
}

func findSiteByID(sites []config.SiteConfig, id string) *config.SiteConfig {
	for i, s := range sites {
		if s.ID == id {
			return &sites[i]
		}
	}
	return nil
}

// indexExtractedFiles 将解压后的HTML文件URL存入Redis
func (c *SitesController) indexExtractedFiles(site *config.SiteConfig, destDir string) {
	if c.redisClient == nil || len(site.Domains) == 0 {
		return
	}

	var htmlFiles []string
	filepath.Walk(destDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(strings.ToLower(info.Name()), ".html") {
			if relPath, err := filepath.Rel(destDir, path); err == nil {
				url := fmt.Sprintf("http://%s:%d/%s", site.Domains[0], site.Port, strings.ReplaceAll(relPath, "\\", "/"))
				htmlFiles = append(htmlFiles, url)
			}
		}
		return nil
	})

	for _, url := range htmlFiles {
		if err := c.redisClient.AddURL(site.ID, url); err != nil {
			logging.DefaultLogger.Info("Failed to add URL to Redis: %v", err)
		}
	}
	if len(htmlFiles) > 0 {
		c.redisClient.SetSiteStats(site.ID, map[string]interface{}{"url_count": len(htmlFiles)})
	}
}
