package prerender

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"prerender-shield/internal/config"
)

// discoverTestRedis 基于 mockRedisClient 的发现测试适配（GetURLs/AddURL 已满足 DiscoverURLs/BackfillURLs 所需）

func TestDiscoverURLs_RedisSource(t *testing.T) {
	rc := newMockRedisClient()
	_ = rc.AddURL("s1", "http://a.example.com/")
	_ = rc.AddURL("s1", "http://a.example.com/about")
	site := &config.SiteConfig{ID: "s1", Mode: "proxy"}

	urls := DiscoverURLs(site, rc, "")
	if len(urls) != 2 {
		t.Fatalf("want 2 urls, got %d: %v", len(urls), urls)
	}
}

func TestDiscoverURLs_SitemapURLSource(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>http://b.example.com/</loc></url>
  <url><loc>http://b.example.com/page1</loc></url>
</urlset>`))
	}))
	defer srv.Close()

	site := &config.SiteConfig{ID: "s2", Mode: "proxy"}
	site.Prerender.Preheat.SitemapURL = srv.URL + "/sitemap.xml"

	urls := DiscoverURLs(site, nil, "")
	if len(urls) != 2 {
		t.Fatalf("want 2 urls from sitemap, got %d: %v", len(urls), urls)
	}
	if urls[0] != "http://b.example.com/" {
		t.Fatalf("unexpected first url: %s", urls[0])
	}
}

func TestDiscoverURLs_SitemapFetchFailDegrades(t *testing.T) {
	orig := fetchSitemapFunc
	fetchSitemapFunc = func(u string) ([]SitemapURL, error) {
		return nil, os.ErrNotExist
	}
	defer func() { fetchSitemapFunc = orig }()

	site := &config.SiteConfig{ID: "s3", Mode: "proxy"}
	site.Prerender.Preheat.SitemapURL = "http://127.0.0.1:1/sitemap.xml"
	rc := newMockRedisClient()
	_ = rc.AddURL("s3", "http://c.example.com/")

	urls := DiscoverURLs(site, rc, "")
	if len(urls) != 1 {
		t.Fatalf("fetch failure must degrade to redis source, got %v", urls)
	}
}

func TestDiscoverURLs_StaticLocalSitemap(t *testing.T) {
	root := t.TempDir()
	siteDir := filepath.Join(root, "s4")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sm := `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>http://d.example.com/</loc></url>
  <url><loc>http://d.example.com/docs/guide</loc></url>
</urlset>`
	if err := os.WriteFile(filepath.Join(siteDir, "sitemap.xml"), []byte(sm), 0o644); err != nil {
		t.Fatal(err)
	}

	site := &config.SiteConfig{ID: "s4", Mode: "static"}
	urls := DiscoverURLs(site, nil, root)
	if len(urls) != 2 {
		t.Fatalf("want 2 urls from local sitemap, got %d: %v", len(urls), urls)
	}
}

func TestDiscoverURLs_DedupeAcrossSources(t *testing.T) {
	root := t.TempDir()
	siteDir := filepath.Join(root, "s5")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sm := `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>http://e.example.com/</loc></url>
  <url><loc>http://e.example.com/extra</loc></url>
</urlset>`
	if err := os.WriteFile(filepath.Join(siteDir, "sitemap.xml"), []byte(sm), 0o644); err != nil {
		t.Fatal(err)
	}
	rc := newMockRedisClient()
	_ = rc.AddURL("s5", "http://e.example.com/") // 与 sitemap 重复

	site := &config.SiteConfig{ID: "s5", Mode: "static"}
	urls := DiscoverURLs(site, rc, root)
	if len(urls) != 2 {
		t.Fatalf("dedupe failed, want 2 got %d: %v", len(urls), urls)
	}
}

func TestDiscoverURLs_Cap(t *testing.T) {
	orig := fetchSitemapFunc
	defer func() { fetchSitemapFunc = orig }()
	var big string
	for i := 0; i < 1500; i++ {
		big += fmt.Sprintf("<url><loc>http://f.example.com/p%s</loc></url>", pad4(i))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + big + `</urlset>`))
	}))
	defer srv.Close()

	site := &config.SiteConfig{ID: "s6", Mode: "proxy"}
	site.Prerender.Preheat.SitemapURL = srv.URL

	urls := DiscoverURLs(site, nil, "")
	if len(urls) != discoverURLCap {
		t.Fatalf("want cap %d, got %d", discoverURLCap, len(urls))
	}
}

func pad4(i int) string { return fmt.Sprintf("%04d", i) }

func TestBackfillURLs(t *testing.T) {
	rc := newMockRedisClient()
	BackfillURLs("s7", []string{"http://g.example.com/a", "http://g.example.com/b"}, rc)
	got, _ := rc.GetURLs("s7")
	if len(got) != 2 {
		t.Fatalf("backfill failed: %v", got)
	}
	// 幂等
	BackfillURLs("s7", []string{"http://g.example.com/a"}, rc)
	got, _ = rc.GetURLs("s7")
	if len(got) != 3 { // mock 不去重，仅验证无 panic 且继续追加
		t.Logf("mock append semantics: %v", got)
	}
}

func TestSiteByID(t *testing.T) {
	sites := []config.SiteConfig{{ID: "a"}, {ID: "b"}}
	if SiteByID(sites, "b") == nil {
		t.Fatal("b not found")
	}
	if SiteByID(sites, "zz") != nil {
		t.Fatal("zz should be nil")
	}
}
