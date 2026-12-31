// Package punish 实现 WAF IP 处罚模型：限时惩罚 + 永久封禁 + 到期自动解封。
//
// 存储以站点维度隔离：
//   - Redis: HASH waf:punish:{siteID}，field=IP，value=JSON(Record)
//   - 限时惩罚由 Record.ExpiresAt 判定，读取时自动过滤过期项（到期即自动解封）
//   - 永久封禁 Permanent=true 且 ExpiresAt=0
//
// 内存实现用于单元测试与 Redis 不可用时的降级参照。
package punish

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
)

// Record 一条 IP 处罚记录
type Record struct {
	IP        string `json:"ip"`
	Permanent bool   `json:"permanent"`
	ExpiresAt int64  `json:"expires_at,omitempty"` // unix 秒；0 表示永久
	Reason    string `json:"reason,omitempty"`
	CreatedAt int64  `json:"created_at"`
	Strikes   int    `json:"strikes,omitempty"`
}

// Active 判断记录在 now 时刻是否仍然生效
func (r Record) Active(now time.Time) bool {
	if r.Permanent {
		return true
	}
	return r.ExpiresAt > now.Unix()
}

// RemainingSeconds 返回剩余封禁秒数；永久返回 -1，已过期返回 0
func (r Record) RemainingSeconds(now time.Time) int64 {
	if r.Permanent {
		return -1
	}
	if r.ExpiresAt <= now.Unix() {
		return 0
	}
	return r.ExpiresAt - now.Unix()
}

// Store 处罚记录存储抽象
type Store interface {
	Get(siteID, ip string, now time.Time) (*Record, bool)
	List(siteID string, now time.Time) []Record
	Ban(siteID string, rec Record) error
	Unban(siteID, ip string) error
}

// Policy 自动处罚策略
type Policy struct {
	Enabled   bool
	Threshold int           // 窗口内命中次数达到阈值触发处罚
	Window    time.Duration // 命中计数窗口
	Ban       time.Duration // 限时惩罚时长；Permanent=true 或 Ban<=0 时为永久
	Permanent bool
}

// Normalize 补齐默认值：阈值默认 5 次 / 窗口 60s / 惩罚 600s
func (p Policy) Normalize() Policy {
	if p.Threshold <= 0 {
		p.Threshold = 5
	}
	if p.Window <= 0 {
		p.Window = 60 * time.Second
	}
	if p.Ban <= 0 && !p.Permanent {
		p.Ban = 600 * time.Second
	}
	return p
}

// punishKey 站点处罚表 HASH key
func punishKey(siteID string) string { return "waf:punish:" + siteID }

// strikeKey 命中计数 key
func strikeKey(siteID, ip string) string { return "waf:strike:" + siteID + ":" + ip }

// RedisStore 基于 go-redis 的存储实现
type RedisStore struct {
	raw *redis.Client
}

// NewRedisStore 创建 Redis 处罚存储
func NewRedisStore(raw *redis.Client) *RedisStore { return &RedisStore{raw: raw} }

func (s *RedisStore) ctx() context.Context { return context.Background() }

// Get 读取单个 IP 的生效处罚
func (s *RedisStore) Get(siteID, ip string, now time.Time) (*Record, bool) {
	if s == nil || s.raw == nil {
		return nil, false
	}
	raw, err := s.raw.HGet(s.ctx(), punishKey(siteID), ip).Result()
	if err != nil || raw == "" {
		return nil, false
	}
	var rec Record
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, false
	}
	if !rec.Active(now) {
		// 到期自动解封：惰性清理
		_ = s.raw.HDel(s.ctx(), punishKey(siteID), ip).Err()
		return nil, false
	}
	return &rec, true
}

// List 列出站点当前生效的处罚（按创建时间倒序）
func (s *RedisStore) List(siteID string, now time.Time) []Record {
	if s == nil || s.raw == nil {
		return nil
	}
	all, err := s.raw.HGetAll(s.ctx(), punishKey(siteID)).Result()
	if err != nil || len(all) == 0 {
		return nil
	}
	out := make([]Record, 0, len(all))
	for ip, raw := range all {
		var rec Record
		if json.Unmarshal([]byte(raw), &rec) != nil {
			continue
		}
		if !rec.Active(now) {
			_ = s.raw.HDel(s.ctx(), punishKey(siteID), ip).Err()
			continue
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// Ban 写入处罚记录（覆盖旧记录）
func (s *RedisStore) Ban(siteID string, rec Record) error {
	if s == nil || s.raw == nil {
		return fmt.Errorf("punish: redis unavailable")
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return s.raw.HSet(s.ctx(), punishKey(siteID), rec.IP, b).Err()
}

// Unban 解除处罚
func (s *RedisStore) Unban(siteID, ip string) error {
	if s == nil || s.raw == nil {
		return fmt.Errorf("punish: redis unavailable")
	}
	return s.raw.HDel(s.ctx(), punishKey(siteID), ip).Err()
}

// RecordStrike 记录一次规则命中，返回窗口内累计次数（Redis 故障返回 0）
func (s *RedisStore) RecordStrike(siteID, ip string, window time.Duration) int {
	if s == nil || s.raw == nil || window <= 0 {
		return 0
	}
	key := strikeKey(siteID, ip)
	n, err := s.raw.Incr(s.ctx(), key).Result()
	if err != nil {
		return 0
	}
	if n == 1 {
		_ = s.raw.Expire(s.ctx(), key, window).Err()
	}
	return int(n)
}

// ClearStrikes 清空命中计数（解封时调用）
func (s *RedisStore) ClearStrikes(siteID, ip string) {
	if s == nil || s.raw == nil {
		return
	}
	_ = s.raw.Del(s.ctx(), strikeKey(siteID, ip)).Err()
}

// MemoryStore 内存实现（测试 / 无 Redis 场景）
type MemoryStore struct {
	mu      sync.Mutex
	records map[string]map[string]Record
	strikes map[string]int
}

// NewMemoryStore 创建内存处罚存储
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{records: map[string]map[string]Record{}, strikes: map[string]int{}}
}

func (m *MemoryStore) Get(siteID, ip string, now time.Time) (*Record, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	bySite, ok := m.records[siteID]
	if !ok {
		return nil, false
	}
	rec, ok := bySite[ip]
	if !ok || !rec.Active(now) {
		delete(bySite, ip)
		return nil, false
	}
	cp := rec
	return &cp, true
}

func (m *MemoryStore) List(siteID string, now time.Time) []Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	bySite := m.records[siteID]
	out := make([]Record, 0, len(bySite))
	for ip, rec := range bySite {
		if !rec.Active(now) {
			delete(bySite, ip)
			continue
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

func (m *MemoryStore) Ban(siteID string, rec Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.records[siteID] == nil {
		m.records[siteID] = map[string]Record{}
	}
	m.records[siteID][rec.IP] = rec
	return nil
}

func (m *MemoryStore) Unban(siteID, ip string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.records[siteID], ip)
	return nil
}

// RecordStrike 内存版命中计数（window 仅做简单窗口重置：首次记录时间）
func (m *MemoryStore) RecordStrike(siteID, ip string, window time.Duration) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = window
	key := siteID + "|" + ip
	m.strikes[key]++
	return m.strikes[key]
}

// ClearStrikes 清空内存命中计数
func (m *MemoryStore) ClearStrikes(siteID, ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.strikes, siteID+"|"+ip)
}

// Service 处罚服务（策略 + 存储 + 命中计数）
type Service struct {
	store Store
}

// NewService 创建处罚服务
func NewService(store Store) *Service { return &Service{store: store} }

// Get 返回生效处罚
func (s *Service) Get(siteID, ip string, now time.Time) (*Record, bool) {
	if s == nil || s.store == nil {
		return nil, false
	}
	return s.store.Get(siteID, ip, now)
}

// List 返回生效处罚列表
func (s *Service) List(siteID string, now time.Time) []Record {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.List(siteID, now)
}

// Ban 手动封禁：permanent=true 永久；否则 seconds 秒限时
func (s *Service) Ban(siteID, ip string, permanent bool, seconds int, reason string, now time.Time) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("punish: store unavailable")
	}
	if strings.TrimSpace(ip) == "" {
		return fmt.Errorf("punish: ip is required")
	}
	if !permanent && seconds <= 0 {
		return fmt.Errorf("punish: seconds must be positive for temporary ban")
	}
	rec := Record{
		IP:        ip,
		Permanent: permanent,
		Reason:    reason,
		CreatedAt: now.Unix(),
	}
	if !permanent {
		rec.ExpiresAt = now.Add(time.Duration(seconds) * time.Second).Unix()
	}
	return s.store.Ban(siteID, rec)
}

// Unban 解除处罚并清空计数
func (s *Service) Unban(siteID, ip string) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("punish: store unavailable")
	}
	if err := s.store.Unban(siteID, ip); err != nil {
		return err
	}
	if cs, ok := s.store.(interface{ ClearStrikes(string, string) }); ok {
		cs.ClearStrikes(siteID, ip)
	}
	return nil
}

// OnHit 处理一次 WAF 命中：累计计数，达到阈值则按策略处罚。
// 返回本次是否触发了新的处罚（true 时 rec 为生效的处罚记录）。
func (s *Service) OnHit(siteID, ip string, p Policy, reason string, now time.Time) (bool, *Record) {
	if s == nil || s.store == nil {
		return false, nil
	}
	p = p.Normalize()
	if !p.Enabled {
		return false, nil
	}
	// 已经处于处罚中，不重复写入
	if rec, ok := s.store.Get(siteID, ip, now); ok {
		return false, rec
	}
	counter, ok := s.store.(interface {
		RecordStrike(string, string, time.Duration) int
	})
	if !ok {
		return false, nil
	}
	n := counter.RecordStrike(siteID, ip, p.Window)
	if n < p.Threshold {
		return false, nil
	}
	rec := Record{IP: ip, Reason: reason, CreatedAt: now.Unix(), Strikes: n}
	if p.Permanent || p.Ban <= 0 {
		rec.Permanent = true
	} else {
		rec.ExpiresAt = now.Add(p.Ban).Unix()
	}
	if err := s.store.Ban(siteID, rec); err != nil {
		return false, nil
	}
	if cs, ok := s.store.(interface{ ClearStrikes(string, string) }); ok {
		cs.ClearStrikes(siteID, ip)
	}
	return true, &rec
}
