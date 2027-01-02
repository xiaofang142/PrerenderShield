package detectors

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"prerender-shield/internal/config"
)

func TestFileIntegrity_AutoRestore(t *testing.T) {
	root := t.TempDir()
	staticDir := filepath.Join(root, "static")
	siteDir := filepath.Join(staticDir, "site1")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	page := filepath.Join(siteDir, "index.html")
	if err := os.WriteFile(page, []byte("original content"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.FileIntegrityConfig{Enabled: true, CheckInterval: 3600, HashAlgorithm: "sha256", AutoRestore: true}
	d := NewFileIntegrityDetector(staticDir, cfg)
	defer func() {
		// 避免 goroutine 泄漏影响其它测试
	}()
	// 篡改文件
	if err := os.WriteFile(page, []byte("<script>hacked</script>"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.checkFileIntegrity()
	// 自动恢复为原内容
	data, err := os.ReadFile(page)
	if err != nil || string(data) != "original content" {
		t.Fatalf("file not restored: %q err=%v", string(data), err)
	}
	// 产生篡改告警（restored=true）
	threats, _ := d.Detect(nil)
	if len(threats) == 0 {
		t.Fatal("tamper threat not emitted")
	}
	if threats[0].SubType != "file_tampered" {
		t.Fatalf("unexpected subtype: %+v", threats[0])
	}
	if restored, _ := threats[0].Details["restored"].(bool); !restored {
		t.Fatalf("restored flag missing: %+v", threats[0].Details)
	}
	_ = time.Now()
}
