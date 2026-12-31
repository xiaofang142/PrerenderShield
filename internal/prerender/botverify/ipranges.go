package botverify

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"prerender-shield/internal/logging"
)

// 官方爬虫 IP 段 JSON 源（2026-03 Google 迁移后的现行 URL；Bing 官宣长期维护地址）。
// 两源 schema 相同：{creationTime, prefixes:[{ipv4Prefix|ipv6Prefix}]}
const (
	googleIPRangesURL = "https://developers.google.com/static/crawling/ipranges/common-crawlers.json"
	bingIPRangesURL   = "https://www.bing.com/toolbox/bingbot.json"
)

// cidrFetchInterval 拉取间隔：Google 源近乎每日刷新，每 12h 拉取足够
const cidrFetchInterval = 12 * time.Hour

// ipRangeFile 官方 IP 段 JSON 结构（Google/Bing 同 schema）
type ipRangeFile struct {
	CreationTime string `json:"creationTime"`
	Prefixes     []struct {
		IPV4Prefix string `json:"ipv4Prefix"`
		IPV6Prefix string `json:"ipv6Prefix"`
	} `json:"prefixes"`
}

// IPRangeList CIDR 列表：本地内存匹配（免 DNS 往返的快路径）
type IPRangeList struct {
	mu      sync.RWMutex
	nets    []*net.IPNet
	fetched time.Time
	source  string
}

// Contains 判断 IP 是否命中任一 CIDR 段
func (l *IPRangeList) Contains(ip net.IP) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, n := range l.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Len 当前段数
func (l *IPRangeList) Len() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.nets)
}

// Stale 列表是否过期（从未拉取成功或超过刷新间隔）
func (l *IPRangeList) Stale() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.fetched.IsZero() || time.Since(l.fetched) > cidrFetchInterval
}

// parseIPRangeFile 解析官方 JSON → net.IPNet 列表
func parseIPRangeFile(data []byte) ([]*net.IPNet, error) {
	var file ipRangeFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if len(file.Prefixes) == 0 {
		return nil, fmt.Errorf("no prefixes in ip ranges file")
	}
	nets := make([]*net.IPNet, 0, len(file.Prefixes))
	for _, p := range file.Prefixes {
		cidr := strings.TrimSpace(p.IPV4Prefix)
		if cidr == "" {
			cidr = strings.TrimSpace(p.IPV6Prefix)
		}
		if cidr == "" {
			continue
		}
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			continue // 单条坏段跳过，不影响其余
		}
		nets = append(nets, n)
	}
	if len(nets) == 0 {
		return nil, fmt.Errorf("all prefixes invalid")
	}
	return nets, nil
}

// fetchIPRanges 拉取官方 IP 段 JSON
func fetchIPRanges(url string) ([]*net.IPNet, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d from %s", resp.StatusCode, url)
	}
	buf := make([]byte, 0, 32*1024)
	tmp := make([]byte, 16*1024)
	for {
		n, err := resp.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			break
		}
	}
	return parseIPRangeFile(buf)
}

// cidrStore 双源 CIDR 存储 + 周期刷新。
// 拉取失败保留旧列表（官方源短时不可达不降级验证能力）；
// 从未成功则为空列表（Contains 恒 false → 落回 rDNS 路径）。
type cidrStore struct {
	google *IPRangeList
	bing   *IPRangeList
	// fetchEnabled=false 时禁用远程拉取（离线环境 PRERENDER_BOTVERIFY_CIDR_FETCH=0）
	fetchEnabled bool
	once         sync.Once
}

var defaultCIDRStore = newDefaultCIDRStore()

// newDefaultCIDRStore 读取环境变量决定是否启用远程拉取
func newDefaultCIDRStore() *cidrStore {
	enabled := os.Getenv("PRERENDER_BOTVERIFY_CIDR_FETCH") != "0"
	return &cidrStore{
		google:       &IPRangeList{source: googleIPRangesURL},
		bing:         &IPRangeList{source: bingIPRangesURL},
		fetchEnabled: enabled,
	}
}

// refreshAll 刷新过期源（并发安全，失败保留旧数据）
func (s *cidrStore) refreshAll() {
	lists := []*IPRangeList{s.google, s.bing}
	for _, l := range lists {
		if !l.Stale() {
			continue
		}
		nets, err := fetchIPRanges(l.source)
		if err != nil {
			logging.DefaultLogger.Warn("botverify CIDR fetch failed from %s: %v", l.source, err)
			// 标记刷新时间防抖：避免每次验证都重试打挂的源
			l.mu.Lock()
			if !l.fetched.IsZero() {
				l.fetched = time.Now().Add(-cidrFetchInterval + time.Hour)
			}
			l.mu.Unlock()
			continue
		}
		l.mu.Lock()
		l.nets = nets
		l.fetched = time.Now()
		l.mu.Unlock()
		logging.DefaultLogger.Info("botverify CIDR refreshed from %s: %d prefixes", l.source, len(nets))
	}
}

// ensureFetched 首次使用时拉取（惰性启动，失败下次再试）
func (s *cidrStore) ensureFetched() {
	if !s.fetchEnabled {
		return
	}
	s.once.Do(func() {
		go func() {
			defer func() { _ = recover() }()
			s.refreshAll()
			// 周期刷新（Google 源近乎每日更新）
			go func() {
				ticker := time.NewTicker(cidrFetchInterval)
				defer ticker.Stop()
				for range ticker.C {
					s.refreshAll()
				}
			}()
		}()
	})
}

// VerifyCIDR CIDR 快路径验证：命中官方段 → verified。
// 返回 (是否命中)。未命中不代表伪造，调用方应继续 rDNS 双向验证。
func VerifyCIDR(ipStr string) bool {
	ip := net.ParseIP(ipStr)
	if ip == nil {
		return false
	}
	defaultCIDRStore.ensureFetched()
	if defaultCIDRStore.google.Contains(ip) || defaultCIDRStore.bing.Contains(ip) {
		return true
	}
	return false
}
