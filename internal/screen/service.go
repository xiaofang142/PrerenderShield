package screen

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-redis/redis/v8"

	"prerender-shield/internal/config"
	"prerender-shield/internal/models"
	"prerender-shield/internal/utils/country"
)

// Store 抽象大屏所需的 Redis 读操作，便于单元测试注入内存实现。
type Store interface {
	GetHour(ctx context.Context, hour int64) (map[string]string, error)
	GetLegacyHour(ctx context.Context, hour int64) (map[string]string, error)
	UniqueIPsHour(ctx context.Context, hour int64) (int64, error)
	UniqueIPs(ctx context.Context, hours []int64) (int64, error)
	RecentAttacks(ctx context.Context, limit int64) ([]AttackRecord, error)
	SiteAttacks(ctx context.Context, siteID string, limit int64) ([]AttackRecord, error)
	Get(ctx context.Context, key string) (string, error)
}

// RedisStore 基于 go-redis 的 Store 实现
type RedisStore struct {
	raw *redis.Client
}

// NewRedisStore 创建 RedisStore
func NewRedisStore(raw *redis.Client) *RedisStore {
	return &RedisStore{raw: raw}
}

// GetHour 读取小时统计
func (s *RedisStore) GetHour(ctx context.Context, hour int64) (map[string]string, error) {
	return s.raw.HGetAll(ctx, fmt.Sprintf("%s%d", KeyHourlyPrefix, hour)).Result()
}

// GetLegacyHour 读取旧版小时统计
func (s *RedisStore) GetLegacyHour(ctx context.Context, hour int64) (map[string]string, error) {
	return s.raw.HGetAll(ctx, fmt.Sprintf("%s%d", LegacyHourlyPrefix, hour)).Result()
}

// UniqueIPsHour 读取某小时独立 IP 数
func (s *RedisStore) UniqueIPsHour(ctx context.Context, hour int64) (int64, error) {
	n, err := s.raw.PFCount(ctx, fmt.Sprintf("%s%d", KeyIPsPrefix, hour)).Result()
	if err == redis.Nil {
		return 0, nil
	}
	return n, err
}

// UniqueIPs 读取多个小时独立 IP 并集基数
func (s *RedisStore) UniqueIPs(ctx context.Context, hours []int64) (int64, error) {
	if len(hours) == 0 {
		return 0, nil
	}
	keys := make([]string, 0, len(hours))
	for _, h := range hours {
		keys = append(keys, fmt.Sprintf("%s%d", KeyIPsPrefix, h))
	}
	n, err := s.raw.PFCount(ctx, keys...).Result()
	if err == redis.Nil {
		return 0, nil
	}
	return n, err
}

// readHoursBatch 使用 Redis pipeline 一次性读取多个小时的统计与独立 IP。
// 旧版统计（waf:stats:hourly:*）仅在新版 key 缺失时用于历史回退。
func (s *RedisStore) readHoursBatch(ctx context.Context, hours []time.Time) (map[int64]hourStat, error) {
	out := make(map[int64]hourStat, len(hours))
	if len(hours) == 0 {
		return out, nil
	}
	pipe := s.raw.Pipeline()
	hashCmds := make([]*redis.StringStringMapCmd, len(hours))
	ipCmds := make([]*redis.IntCmd, len(hours))
	for i, h := range hours {
		ts := h.Unix()
		hashCmds[i] = pipe.HGetAll(ctx, fmt.Sprintf("%s%d", KeyHourlyPrefix, ts))
		ipCmds[i] = pipe.PFCount(ctx, fmt.Sprintf("%s%d", KeyIPsPrefix, ts))
	}
	_, _ = pipe.Exec(ctx)

	legacyIdx := make([]int, 0, len(hours))
	for i, h := range hours {
		ts := h.Unix()
		st := hourStat{hour: ts, time: h}
		m, err := hashCmds[i].Result()
		if err == nil && len(m) > 0 {
			st.total = parseInt64(m["total"])
			st.blocked = parseInt64(m["blocked"])
			st.bytes = parseInt64(m["bytes"])
			if n, err := ipCmds[i].Result(); err == nil {
				st.ips = n
			}
		} else {
			legacyIdx = append(legacyIdx, i)
		}
		out[ts] = st
	}
	if len(legacyIdx) == 0 {
		return out, nil
	}

	// 历史数据回退：仅对缺失的小时批量读取旧版 key
	legacyCmds := make(map[int]*redis.StringStringMapCmd, len(legacyIdx))
	lp := s.raw.Pipeline()
	for _, idx := range legacyIdx {
		ts := hours[idx].Unix()
		legacyCmds[idx] = lp.HGetAll(ctx, fmt.Sprintf("%s%d", LegacyHourlyPrefix, ts))
	}
	_, _ = lp.Exec(ctx)
	for _, idx := range legacyIdx {
		m, err := legacyCmds[idx].Result()
		if err != nil || len(m) == 0 {
			continue
		}
		ts := hours[idx].Unix()
		st := out[ts]
		st.total = parseInt64(m["total"])
		st.blocked = parseInt64(m["blocked"])
		out[ts] = st
	}
	return out, nil
}

// RecentAttacks 读取全局拦截事件列表
func (s *RedisStore) RecentAttacks(ctx context.Context, limit int64) ([]AttackRecord, error) {
	raws, err := s.raw.LRange(ctx, KeyAttacks, 0, limit-1).Result()
	if err != nil {
		return nil, err
	}
	out := make([]AttackRecord, 0, len(raws))
	for _, raw := range raws {
		var a AttackRecord
		if json.Unmarshal([]byte(raw), &a) == nil {
			if a.AttackType == "" {
				a.AttackType = ClassifyAttack(a.RuleID, a.Reason)
			}
			out = append(out, a)
		}
	}
	return out, nil
}

// SiteAttacks 读取旧版按站点存储的拦截日志（models.AccessLog 结构）
func (s *RedisStore) SiteAttacks(ctx context.Context, siteID string, limit int64) ([]AttackRecord, error) {
	raws, err := s.raw.LRange(ctx, fmt.Sprintf("waf:attacks:%s", siteID), 0, limit-1).Result()
	if err != nil {
		return nil, err
	}
	out := make([]AttackRecord, 0, len(raws))
	for _, raw := range raws {
		var l models.AccessLog
		if json.Unmarshal([]byte(raw), &l) != nil {
			continue
		}
		out = append(out, AttackRecord{
			ID:         l.ID,
			SiteID:     l.SiteID,
			IP:         l.IPAddress,
			Country:    l.Country,
			City:       l.City,
			Method:     l.Method,
			Path:       l.RequestPath,
			UserAgent:  l.UserAgent,
			RuleID:     l.RuleID,
			Reason:     l.Reason,
			AttackType: ClassifyAttack(l.RuleID, l.Reason),
			Time:       l.CreatedAt,
		})
	}
	return out, nil
}

// Get 读取字符串键
func (s *RedisStore) Get(ctx context.Context, key string) (string, error) {
	v, err := s.raw.Get(ctx, key).Result()
	if err == redis.Nil {
		return "", nil
	}
	return v, err
}

// VisitStatsProvider 访问地理统计来源（*logging.VisitLogManager 满足）
type VisitStatsProvider interface {
	GetVisitStats(site string, startTime, endTime time.Time) ([]map[string]interface{}, error)
	GetAccessStats(startTime, endTime time.Time) (int64, int64, int64)
}

// Service 大屏数据聚合服务
type Service struct {
	store   Store
	cfgFunc func() *config.Config
	visits  VisitStatsProvider
	tracker *Tracker
	now     func() time.Time
}

// NewService 创建大屏服务
func NewService(raw *redis.Client, cfgFunc func() *config.Config, visits VisitStatsProvider) *Service {
	var store Store = &emptyStore{}
	if raw != nil {
		store = NewRedisStore(raw)
	}
	return &Service{store: store, cfgFunc: cfgFunc, visits: visits, tracker: Default, now: time.Now}
}

// NewServiceWithStore 使用自定义 Store 创建服务（测试用）
func NewServiceWithStore(store Store, cfgFunc func() *config.Config, visits VisitStatsProvider) *Service {
	return &Service{store: store, cfgFunc: cfgFunc, visits: visits, tracker: Default, now: time.Now}
}

// SetTracker 注入自定义采集器（测试用）
func (s *Service) SetTracker(t *Tracker) { s.tracker = t }

// SetNow 注入时钟（测试用）
func (s *Service) SetNow(fn func() time.Time) { s.now = fn }

type emptyStore struct{}

func (e *emptyStore) GetHour(context.Context, int64) (map[string]string, error) { return nil, nil }
func (e *emptyStore) GetLegacyHour(context.Context, int64) (map[string]string, error) {
	return nil, nil
}
func (e *emptyStore) UniqueIPsHour(context.Context, int64) (int64, error)          { return 0, nil }
func (e *emptyStore) UniqueIPs(context.Context, []int64) (int64, error)            { return 0, nil }
func (e *emptyStore) RecentAttacks(context.Context, int64) ([]AttackRecord, error) { return nil, nil }
func (e *emptyStore) SiteAttacks(context.Context, string, int64) ([]AttackRecord, error) {
	return nil, nil
}
func (e *emptyStore) Get(context.Context, string) (string, error) { return "", nil }

// ─── 对外响应结构 ───

// RangeInfo 时间范围
type RangeInfo struct {
	Key   string `json:"key"`
	Start string `json:"start"`
	End   string `json:"end"`
}

// StatCompare 统计对比
type StatCompare struct {
	Total         int64   `json:"total"`
	PrevTotal     int64   `json:"prevTotal"`
	PrevFullTotal int64   `json:"prevFullTotal"`
	DeltaPercent  float64 `json:"deltaPercent"`
}

// Summary 概览头部统计
type Summary struct {
	Requests  StatCompare `json:"requests"`
	Malicious StatCompare `json:"malicious"`
}

// TrafficPoint 流量过滤请求图数据点
type TrafficPoint struct {
	Time      string `json:"time"`
	Timestamp int64  `json:"timestamp"`
	Total     int64  `json:"total"`
	Filtered  int64  `json:"filtered"`
	Blocked   int64  `json:"blocked"`
	Bytes     int64  `json:"bytes"`
	IPs       int64  `json:"ips"`
}

// RealtimeInfo 实时指标（QPS / 带宽）
type RealtimeInfo struct {
	QPS       RealtimeSeries `json:"qps"`
	Bandwidth RealtimeSeries `json:"bandwidth"`
}

// RealtimeSeries 实时序列
type RealtimeSeries struct {
	Current float64         `json:"current"`
	Points  []RealtimePoint `json:"points"`
}

// AccessStats PV/UV/独立IP
type AccessStats struct {
	PV     int64   `json:"pv"`
	UV     int64   `json:"uv"`
	IP     int64   `json:"ip"`
	PVDiff float64 `json:"pvDiff"`
	UVDiff float64 `json:"uvDiff"`
	IPDiff float64 `json:"ipDiff"`
}

// CountryStat 国家/省份统计
type CountryStat struct {
	Name  string `json:"name"`
	Value int64  `json:"value"`
	Code  string `json:"code,omitempty"`
}

// MapData 访问/拦截地图数据
type MapData struct {
	WorldRequests []CountryStat `json:"worldRequests"`
	WorldAttacks  []CountryStat `json:"worldAttacks"`
	ChinaRequests []CountryStat `json:"chinaRequests"`
	ChinaAttacks  []CountryStat `json:"chinaAttacks"`
}

// OverviewResponse 浅色流量看板响应
type OverviewResponse struct {
	Range         RangeInfo      `json:"range"`
	Summary       Summary        `json:"summary"`
	TrafficSeries []TrafficPoint `json:"trafficSeries"`
	Realtime      RealtimeInfo   `json:"realtime"`
	Access        AccessStats    `json:"access"`
	Map           MapData        `json:"map"`
	GeneratedAt   string         `json:"generatedAt"`
}

// BigStats 深色态势大屏头部统计
type BigStats struct {
	TodayRequests     int64 `json:"todayRequests"`
	MaliciousRequests int64 `json:"maliciousRequests"`
	TotalBlocked      int64 `json:"totalBlocked"`
	TodayBlocked      int64 `json:"todayBlocked"`
}

// DayStats 7 天趋势点
type DayStats struct {
	Date     string `json:"date"`
	Requests int64  `json:"requests"`
	Blocked  int64  `json:"blocked"`
}

// BlockType 拦截类型统计
type BlockType struct {
	Key     string  `json:"key"`
	Value   int64   `json:"value"`
	Percent float64 `json:"percent"`
}

// ArcPoint 攻击飞线端点
type ArcPoint struct {
	Name string  `json:"name"`
	Lng  float64 `json:"lng"`
	Lat  float64 `json:"lat"`
}

// AttackArc 攻击飞线
type AttackArc struct {
	From  ArcPoint `json:"from"`
	To    ArcPoint `json:"to"`
	Value int64    `json:"value"`
}

// AttackMapData 攻击地图
type AttackMapData struct {
	Countries []CountryStat `json:"countries"`
	Arcs      []AttackArc   `json:"arcs"`
	Target    ArcPoint      `json:"target"`
}

// DefenseItem 实时 WEB 防护列表项
type DefenseItem struct {
	Rank        int    `json:"rank"`
	IP          string `json:"ip"`
	Country     string `json:"country"`
	CountryCode string `json:"countryCode"`
	City        string `json:"city"`
	Count       int64  `json:"count"`
	LastTime    string `json:"lastTime"`
}

// AttackView 最新攻击详情
type AttackView struct {
	IP          string `json:"ip"`
	Country     string `json:"country"`
	CountryCode string `json:"countryCode"`
	City        string `json:"city"`
	AttackType  string `json:"attackType"`
	Domain      string `json:"domain"`
	SiteID      string `json:"siteId"`
	Time        string `json:"time"`
	Path        string `json:"path"`
	Method      string `json:"method"`
	RuleID      string `json:"ruleId"`
	Reason      string `json:"reason"`
}

// BigScreenResponse 深色态势大屏响应
type BigScreenResponse struct {
	Stats           BigStats      `json:"stats"`
	Trend7d         []DayStats    `json:"trend7d"`
	Realtime        RealtimeInfo  `json:"realtime"`
	BlockTypes      []BlockType   `json:"blockTypes"`
	AttackMap       AttackMapData `json:"attackMap"`
	RealtimeDefense []DefenseItem `json:"realtimeDefense"`
	LatestAttack    *AttackView   `json:"latestAttack"`
	GeneratedAt     string        `json:"generatedAt"`
}

// ─── 时间范围解析 ───

// ResolveRange 解析 range/start/end 参数为本地时间范围（左闭右开）
func ResolveRange(rangeKey, startStr, endStr string, now time.Time) (time.Time, time.Time, string, error) {
	loc := now.Location()
	now = now.In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch strings.ToLower(strings.TrimSpace(rangeKey)) {
	case "", "today":
		return todayStart, now, "today", nil
	case "yesterday":
		start := todayStart.AddDate(0, 0, -1)
		return start, todayStart, "yesterday", nil
	case "custom":
		if startStr == "" || endStr == "" {
			return time.Time{}, time.Time{}, "", fmt.Errorf("custom range requires start and end")
		}
		start, err := parseTimeParam(startStr, loc, false)
		if err != nil {
			return time.Time{}, time.Time{}, "", fmt.Errorf("invalid start: %w", err)
		}
		end, err := parseTimeParam(endStr, loc, true)
		if err != nil {
			return time.Time{}, time.Time{}, "", fmt.Errorf("invalid end: %w", err)
		}
		if !end.After(start) {
			return time.Time{}, time.Time{}, "", fmt.Errorf("end must be after start")
		}
		if end.Sub(start) > 31*24*time.Hour {
			return time.Time{}, time.Time{}, "", fmt.Errorf("range too large (max 31 days)")
		}
		return start, end, "custom", nil
	default:
		return time.Time{}, time.Time{}, "", fmt.Errorf("unsupported range: %s", rangeKey)
	}
}

func parseTimeParam(v string, loc *time.Location, isEnd bool) (time.Time, error) {
	v = strings.TrimSpace(v)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return t.In(loc), nil
		}
	}
	if t, err := time.ParseInLocation("2006-01-02", v, loc); err == nil {
		if isEnd {
			return t.AddDate(0, 0, 1), nil
		}
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04", v, loc); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("unrecognized time: %s", v)
}

// ─── 小时数据读取 ───

type hourStat struct {
	hour    int64
	time    time.Time
	total   int64
	blocked int64
	bytes   int64
	ips     int64
}

// hourFloor 将时间对齐到其所在本地时区的整点小时开始。
// 不能用 time.Truncate(time.Hour)：它按 UTC 整点截断，在 +05:30 等
// 非整小时偏移时区会导致小时桶错位、横轴标签错误。
func hourFloor(t time.Time) time.Time {
	loc := t.Location()
	t = t.In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, loc)
}

// hoursBetween 返回 [start, end) 覆盖的小时序列（按本地整点对齐）
func hoursBetween(start, end time.Time) []time.Time {
	if !end.After(start) {
		return nil
	}
	first := hourFloor(start)
	last := hourFloor(end.Add(-time.Nanosecond))
	var out []time.Time
	for h := first; !h.After(last); h = h.Add(time.Hour) {
		out = append(out, h)
	}
	return out
}

func (s *Service) readHours(ctx context.Context, start, end time.Time) []hourStat {
	hours := hoursBetween(start, end)
	out := make([]hourStat, 0, len(hours))
	if len(hours) == 0 {
		return out
	}
	// 生产实现（RedisStore）走 pipeline 批量读取，避免 24~744 个小时键的顺序往返
	if bs, ok := s.store.(interface {
		readHoursBatch(context.Context, []time.Time) (map[int64]hourStat, error)
	}); ok {
		if m, err := bs.readHoursBatch(ctx, hours); err == nil {
			for _, h := range hours {
				if st, exists := m[h.Unix()]; exists {
					out = append(out, st)
				} else {
					out = append(out, hourStat{hour: h.Unix(), time: h})
				}
			}
			return out
		}
	}
	for _, h := range hours {
		ts := h.Unix()
		stat := hourStat{hour: ts, time: h}
		if m, err := s.store.GetHour(ctx, ts); err == nil && len(m) > 0 {
			stat.total = parseInt64(m["total"])
			stat.blocked = parseInt64(m["blocked"])
			stat.bytes = parseInt64(m["bytes"])
			if ips, err := s.store.UniqueIPsHour(ctx, ts); err == nil {
				stat.ips = ips
			}
		} else if legacy, err := s.store.GetLegacyHour(ctx, ts); err == nil && len(legacy) > 0 {
			// 历史数据回退：旧版仅记录 total/blocked
			stat.total = parseInt64(legacy["total"])
			stat.blocked = parseInt64(legacy["blocked"])
		}
		out = append(out, stat)
	}
	return out
}

func parseInt64(s string) int64 {
	v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return v
}

func sumHours(stats []hourStat) (total, blocked, bytes int64) {
	for _, h := range stats {
		total += h.total
		blocked += h.blocked
		bytes += h.bytes
	}
	return
}

func deltaPercent(cur, prev int64) float64 {
	if prev == 0 {
		if cur > 0 {
			return 100
		}
		return 0
	}
	return math.Round(float64(cur-prev)/float64(prev)*10000) / 100
}

// ─── 概览（浅色大屏） ───

// Overview 获取浅色流量看板数据
func (s *Service) Overview(rangeKey, startStr, endStr string) (*OverviewResponse, error) {
	now := s.now()
	start, end, key, err := ResolveRange(rangeKey, startStr, endStr, now)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	stats := s.readHours(ctx, start, end)
	curTotal, curBlocked, _ := sumHours(stats)

	// 上一周期（同比）：同长度窗口平移到前一天；另计算前一日全天总数
	prevStats := s.readHours(ctx, start.Add(-24*time.Hour), end.Add(-24*time.Hour))
	prevTotal, prevBlocked, _ := sumHours(prevStats)
	prevDayStart := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location()).AddDate(0, 0, -1)
	prevDayFullTotal, prevDayFullBlocked, _ := sumHours(s.readHours(ctx, prevDayStart, prevDayStart.AddDate(0, 0, 1)))

	resp := &OverviewResponse{
		Range: RangeInfo{
			Key:   key,
			Start: start.Format("2006-01-02 15:04:05"),
			End:   end.Format("2006-01-02 15:04:05"),
		},
		Summary: Summary{
			Requests: StatCompare{
				Total: curTotal, PrevTotal: prevTotal, PrevFullTotal: prevDayFullTotal,
				DeltaPercent: deltaPercent(curTotal, prevTotal),
			},
			Malicious: StatCompare{
				Total: curBlocked, PrevTotal: prevBlocked, PrevFullTotal: prevDayFullBlocked,
				DeltaPercent: deltaPercent(curBlocked, prevBlocked),
			},
		},
		TrafficSeries: make([]TrafficPoint, 0, len(stats)),
		GeneratedAt:   now.Format("2006-01-02 15:04:05"),
	}

	multiDay := end.Sub(start) > 26*time.Hour
	for _, h := range stats {
		label := h.time.Format("15:00")
		if multiDay {
			label = h.time.Format("01-02 15:00")
		}
		resp.TrafficSeries = append(resp.TrafficSeries, TrafficPoint{
			Time:      label,
			Timestamp: h.hour * 1000,
			Total:     h.total,
			Filtered:  maxInt64(h.total-h.blocked, 0),
			Blocked:   h.blocked,
			Bytes:     h.bytes,
			IPs:       h.ips,
		})
	}

	// 实时 QPS / 带宽
	var snap RealtimeSnapshot
	if s.tracker != nil {
		snap = s.tracker.Snapshot(60)
	} else {
		snap = RealtimeSnapshot{Points: []RealtimePoint{}}
	}
	resp.Realtime = buildRealtimeInfo(snap)

	// PV/UV/独立IP 及同比
	hours := hoursBetween(start, end)
	prevHours := hoursBetween(start.Add(-24*time.Hour), end.Add(-24*time.Hour))
	var uniqueIP, prevUniqueIP int64
	if len(hours) > 0 {
		uniqueIP, _ = s.store.UniqueIPs(ctx, hourUnixList(hours))
	}
	if len(prevHours) > 0 {
		prevUniqueIP, _ = s.store.UniqueIPs(ctx, hourUnixList(prevHours))
	}
	pv := curTotal
	uv := uniqueIP
	prevUV := prevUniqueIP
	prevIPBase := prevUniqueIP
	if s.visits != nil {
		if p, u, ip := s.visits.GetAccessStats(start, end); p > 0 {
			// 访问日志存在时保留更有意义的 UV（IP+UA 去重）
			if u > 0 {
				uv = u
			}
			if ip > 0 {
				uniqueIP = maxInt64(uniqueIP, ip)
			}
		}
		// 同比基线同样采用访问日志统计，避免「UV(访问日志) vs 上期独立IP(HLL)」口径错配
		prevStart := start.Add(-24 * time.Hour)
		prevEnd := end.Add(-24 * time.Hour)
		if _, pu, pip := s.visits.GetAccessStats(prevStart, prevEnd); pu > 0 {
			prevUV = pu
			if pip > 0 {
				prevIPBase = maxInt64(prevIPBase, pip)
			}
		}
	}
	resp.Access = AccessStats{
		PV: pv, UV: uv, IP: uniqueIP,
		PVDiff: deltaPercent(pv, prevTotal),
		UVDiff: deltaPercent(uv, prevUV),
		IPDiff: deltaPercent(uniqueIP, prevIPBase),
	}

	// 地图数据
	attacks, _ := s.RecentAttacks(ctx, 1000)
	resp.Map = s.buildMapData(ctx, attacks, start, end)
	return resp, nil
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func hourUnixList(hours []time.Time) []int64 {
	out := make([]int64, 0, len(hours))
	for _, h := range hours {
		out = append(out, h.Unix())
	}
	return out
}

func buildRealtimeInfo(snap RealtimeSnapshot) RealtimeInfo {
	pts := snap.Points
	if pts == nil {
		pts = []RealtimePoint{}
	}
	return RealtimeInfo{
		QPS:       RealtimeSeries{Current: snap.QPS, Points: pts},
		Bandwidth: RealtimeSeries{Current: snap.Bandwidth, Points: pts},
	}
}

// RecentAttacks 读取最近的拦截事件：优先全局列表，空时回退旧版按站点日志
func (s *Service) RecentAttacks(ctx context.Context, limit int64) ([]AttackRecord, error) {
	attacks, err := s.store.RecentAttacks(ctx, limit)
	if err != nil {
		return nil, err
	}
	if len(attacks) == 0 && s.cfgFunc != nil {
		if cfg := s.cfgFunc(); cfg != nil {
			for _, site := range cfg.Sites {
				more, err := s.store.SiteAttacks(ctx, site.ID, limit)
				if err == nil && len(more) > 0 {
					attacks = append(attacks, more...)
				}
			}
			sort.SliceStable(attacks, func(i, j int) bool { return attacks[i].Time.After(attacks[j].Time) })
			if int64(len(attacks)) > limit {
				attacks = attacks[:limit]
			}
		}
	}
	// 补齐 SiteID / 类型
	for i := range attacks {
		if attacks[i].AttackType == "" {
			attacks[i].AttackType = ClassifyAttack(attacks[i].RuleID, attacks[i].Reason)
		}
	}
	return attacks, nil
}

// enrichGeo 用 GeoIP 缓存补齐攻击事件的归属地（未命中时后台解析，下次轮询生效）
func (s *Service) enrichGeo(a *AttackRecord) {
	if a.Country != "" && a.Country != "Unknown" {
		if a.CountryCode == "" {
			a.CountryCode = guessCountryCode(a.Country)
		}
		return
	}
	if s.tracker == nil || a.IP == "" {
		return
	}
	countryName, code, city, _, _ := s.tracker.LookupGeo(a.IP)
	if countryName != "" {
		if countryName == "Local" {
			a.Country = "Local"
			a.CountryCode = "Local"
			a.City = "Local"
			return
		}
		a.Country = country.GetCountryName(code)
		if a.Country == "" || a.Country == code {
			a.Country = countryName
		}
		a.CountryCode = code
		if city != "" {
			a.City = city
		}
	}
}

func guessCountryCode(name string) string {
	if name == "" || name == "Unknown" || name == "Local" {
		return ""
	}
	for code, n := range country.CodeToName {
		if strings.EqualFold(n, name) {
			return code
		}
	}
	return ""
}

func (s *Service) buildMapData(ctx context.Context, attacks []AttackRecord, start, end time.Time) MapData {
	md := MapData{
		WorldRequests: []CountryStat{}, WorldAttacks: []CountryStat{},
		ChinaRequests: []CountryStat{}, ChinaAttacks: []CountryStat{},
	}
	// 请求地理分布：来自访问日志已解析的经纬度
	if s.visits != nil {
		if geoStats, err := s.visits.GetVisitStats("", start, end); err == nil {
			reqByCountry := map[string]*CountryStat{}
			reqByProvince := map[string]*CountryStat{}
			for _, item := range geoStats {
				count := toInt64(item["count"])
				if count <= 0 {
					continue
				}
				code, _ := item["country_code"].(string)
				name, _ := item["country"].(string)
				city, _ := item["city"].(string)
				enName := country.GetCountryName(code)
				if enName == "" || enName == code {
					enName = country.GetCountryName(name)
				}
				if enName == "" || enName == name && code == "" {
					continue
				}
				key := enName
				cs := reqByCountry[key]
				if cs == nil {
					cs = &CountryStat{Name: enName, Code: code}
					reqByCountry[key] = cs
				}
				if cs.Code == "" {
					cs.Code = code
				}
				cs.Value += count
				if strings.EqualFold(code, "CN") {
					if prov := chinaProvince(city); prov != "" {
						ps := reqByProvince[prov]
						if ps == nil {
							ps = &CountryStat{Name: prov}
							reqByProvince[prov] = ps
						}
						ps.Value += count
					}
				}
			}
			md.WorldRequests = sortCountryStats(reqByCountry)
			md.ChinaRequests = sortCountryStats(reqByProvince)
		}
	}

	atkByCountry := map[string]*CountryStat{}
	atkByProvince := map[string]*CountryStat{}
	for i := range attacks {
		a := attacks[i]
		if a.Time.Before(start) || !a.Time.Before(end) {
			continue
		}
		s.enrichGeo(&a)
		if a.Country == "" || a.Country == "Unknown" || a.Country == "Local" {
			continue
		}
		// 非中国地区统一归入国家统计
		enName := a.Country
		if a.CountryCode != "" {
			if n := country.GetCountryName(a.CountryCode); n != "" {
				enName = n
			}
		}
		cs := atkByCountry[enName]
		if cs == nil {
			cs = &CountryStat{Name: enName, Code: a.CountryCode}
			atkByCountry[enName] = cs
		}
		cs.Value++
		if a.CountryCode == "CN" {
			if prov := chinaProvince(a.City); prov != "" {
				ps := atkByProvince[prov]
				if ps == nil {
					ps = &CountryStat{Name: prov}
					atkByProvince[prov] = ps
				}
				ps.Value++
			}
		}
	}
	md.WorldAttacks = sortCountryStats(atkByCountry)
	md.ChinaAttacks = sortCountryStats(atkByProvince)
	return md
}

func sortCountryStats(m map[string]*CountryStat) []CountryStat {
	out := make([]CountryStat, 0, len(m))
	for _, v := range m {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func toInt64(v interface{}) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case int32:
		return int64(n)
	default:
		return 0
	}
}

// ─── 态势大屏（深色） ───

// BigScreen 获取深色 WAF 态势大屏数据
func (s *Service) BigScreen() (*BigScreenResponse, error) {
	now := s.now()
	loc := now.Location()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	ctx := context.Background()

	// 今日统计
	todayStats := s.readHours(ctx, todayStart, now.Add(time.Second))
	todayTotal, todayBlocked, _ := sumHours(todayStats)

	// 7 天趋势（含今天）
	trendStart := todayStart.AddDate(0, 0, -6)
	weekStats := s.readHours(ctx, trendStart, now.Add(time.Second))
	byDay := make(map[string]*DayStats)
	for i := 0; i < 7; i++ {
		d := trendStart.AddDate(0, 0, i)
		byDay[d.Format("2006-01-02")] = &DayStats{Date: d.Format("01-02")}
	}
	for _, h := range weekStats {
		key := h.time.Format("2006-01-02")
		if d := byDay[key]; d != nil {
			d.Requests += h.total
			d.Blocked += h.blocked
		}
	}
	trend := make([]DayStats, 0, 7)
	for i := 0; i < 7; i++ {
		d := trendStart.AddDate(0, 0, i).Format("2006-01-02")
		trend = append(trend, *byDay[d])
	}

	// 全局累计拦截（新旧计数取较大值，兼容历史数据）
	var totalBlocked int64
	if v, _ := s.store.Get(ctx, KeyGlobalBlocked); v != "" {
		totalBlocked = parseInt64(v)
	}
	if v, _ := s.store.Get(ctx, LegacyGlobalBlocked); v != "" {
		if legacy := parseInt64(v); legacy > totalBlocked {
			totalBlocked = legacy
		}
	}

	resp := &BigScreenResponse{
		Stats: BigStats{
			TodayRequests:     todayTotal,
			MaliciousRequests: todayBlocked,
			TotalBlocked:      totalBlocked,
			TodayBlocked:      todayBlocked,
		},
		Trend7d:     trend,
		BlockTypes:  []BlockType{},
		GeneratedAt: now.Format("2006-01-02 15:04:05"),
	}

	var snap RealtimeSnapshot
	if s.tracker != nil {
		snap = s.tracker.Snapshot(60)
	} else {
		snap = RealtimeSnapshot{Points: []RealtimePoint{}}
	}
	resp.Realtime = buildRealtimeInfo(snap)

	// 今日拦截事件
	attacks, _ := s.RecentAttacks(ctx, 1000)
	siteMap := s.siteMeta()
	typeCounts := map[string]int64{}
	ipAgg := map[string]*DefenseItem{}
	countryAgg := map[string]*CountryStat{}

	var latest *AttackRecord
	var latestResolved *AttackView

	for i := range attacks {
		a := attacks[i]
		if a.Time.IsZero() {
			continue
		}
		inToday := !a.Time.Before(todayStart) && !a.Time.After(now.Add(time.Second))
		if !inToday {
			continue
		}
		s.enrichGeo(&a)
		typeCounts[a.AttackType]++

		// 按 IP 聚合实时防护列表
		item := ipAgg[a.IP]
		if item == nil {
			item = &DefenseItem{
				IP: a.IP, Country: a.Country, CountryCode: a.CountryCode, City: a.City,
			}
			ipAgg[a.IP] = item
		}
		item.Count++
		if a.Time.Format("2006-01-02 15:04:05") > item.LastTime {
			item.LastTime = a.Time.Format("2006-01-02 15:04:05")
			if item.Country == "" {
				item.Country, item.CountryCode, item.City = a.Country, a.CountryCode, a.City
			}
		}

		// 国家/省份聚合（本地回环攻击不参与国家地图统计）
		if a.Country != "" && a.Country != "Unknown" && a.Country != "Local" {
			enName := a.Country
			if a.CountryCode != "" && a.Country != "Local" {
				if n := country.GetCountryName(a.CountryCode); n != "" {
					enName = n
				}
			}
			cs := countryAgg[enName]
			if cs == nil {
				cs = &CountryStat{Name: enName, Code: a.CountryCode}
				countryAgg[enName] = cs
			}
			cs.Value++
		}

		if latest == nil || a.Time.After(latest.Time) {
			cp := a
			latest = &cp
		}
	}

	// 拦截类型占比
	totalTypes := int64(0)
	for _, c := range typeCounts {
		totalTypes += c
	}
	typeKeys := make([]string, 0, len(typeCounts))
	for k := range typeCounts {
		typeKeys = append(typeKeys, k)
	}
	sort.Slice(typeKeys, func(i, j int) bool {
		if typeCounts[typeKeys[i]] != typeCounts[typeKeys[j]] {
			return typeCounts[typeKeys[i]] > typeCounts[typeKeys[j]]
		}
		return typeKeys[i] < typeKeys[j]
	})
	for _, k := range typeKeys {
		pct := 0.0
		if totalTypes > 0 {
			pct = math.Round(float64(typeCounts[k])/float64(totalTypes)*1000) / 10
		}
		resp.BlockTypes = append(resp.BlockTypes, BlockType{Key: k, Value: typeCounts[k], Percent: pct})
	}

	// 实时 WEB 防护：按拦截次数倒序
	defense := make([]DefenseItem, 0, len(ipAgg))
	for _, item := range ipAgg {
		defense = append(defense, *item)
	}
	sort.Slice(defense, func(i, j int) bool {
		if defense[i].Count != defense[j].Count {
			return defense[i].Count > defense[j].Count
		}
		return defense[i].LastTime > defense[j].LastTime
	})
	if len(defense) > 20 {
		defense = defense[:20]
	}
	for i := range defense {
		defense[i].Rank = i + 1
	}
	resp.RealtimeDefense = defense

	// 攻击地图（国家 + 飞线）
	target := ArcPoint{Name: "Beijing", Lng: 116.4074, Lat: 39.9042}
	if s.tracker != nil {
		if loc := s.tracker.ServerLocation(); loc != nil && loc.Latitude != 0 {
			target = ArcPoint{Name: loc.City, Lng: loc.Longitude, Lat: loc.Latitude}
		}
	}
	countryList := make([]CountryStat, 0, len(countryAgg))
	coords := countryCentroids()
	for _, cs := range countryAgg {
		countryList = append(countryList, *cs)
	}
	sort.Slice(countryList, func(i, j int) bool {
		if countryList[i].Value != countryList[j].Value {
			return countryList[i].Value > countryList[j].Value
		}
		return countryList[i].Name < countryList[j].Name
	})
	arcs := make([]AttackArc, 0)
	for _, cs := range countryList {
		c, ok := coords[cs.Name]
		if !ok {
			if cs.Code != "" {
				c, ok = coords[cs.Code]
			}
		}
		if !ok {
			continue
		}
		if math.Abs(c[0]-target.Lng) < 0.001 && math.Abs(c[1]-target.Lat) < 0.001 {
			continue
		}
		arcs = append(arcs, AttackArc{
			From:  ArcPoint{Name: cs.Name, Lng: c[0], Lat: c[1]},
			To:    target,
			Value: cs.Value,
		})
	}
	resp.AttackMap = AttackMapData{Countries: countryList, Arcs: arcs, Target: target}

	// 最新攻击详情
	if latest != nil {
		site := siteMap[latest.SiteID]
		latestResolved = &AttackView{
			IP:          latest.IP,
			Country:     latest.Country,
			CountryCode: latest.CountryCode,
			City:        latest.City,
			AttackType:  latest.AttackType,
			Domain:      site.domain,
			SiteID:      latest.SiteID,
			Time:        latest.Time.Format("2006-01-02 15:04:05"),
			Path:        latest.Path,
			Method:      latest.Method,
			RuleID:      latest.RuleID,
			Reason:      latest.Reason,
		}
	}
	resp.LatestAttack = latestResolved
	return resp, nil
}

type siteMetaInfo struct {
	domain string
	name   string
}

func (s *Service) siteMeta() map[string]siteMetaInfo {
	out := map[string]siteMetaInfo{}
	if s.cfgFunc == nil {
		return out
	}
	cfg := s.cfgFunc()
	if cfg == nil {
		return out
	}
	for _, site := range cfg.Sites {
		dom := site.Name
		if len(site.Domains) > 0 && site.Domains[0] != "" {
			dom = site.Domains[0]
		}
		out[site.ID] = siteMetaInfo{domain: dom, name: site.Name}
	}
	return out
}

// chinaProvince 将城市/省份名称归一为 ECharts 中国地图省份名
func chinaProvince(city string) string {
	if city == "" {
		return ""
	}
	c := strings.TrimSpace(city)
	provinceNames := []string{"北京", "天津", "上海", "重庆", "河北", "山西", "辽宁", "吉林", "黑龙江", "江苏", "浙江", "安徽", "福建", "江西", "山东", "河南", "湖北", "湖南", "广东", "海南", "四川", "贵州", "云南", "陕西", "甘肃", "青海", "台湾", "内蒙古", "广西", "西藏", "宁夏", "新疆", "香港", "澳门"}
	for _, p := range provinceNames {
		if strings.Contains(c, p) {
			return p
		}
	}
	lower := strings.ToLower(c)
	alias := map[string]string{
		"beijing": "北京", "tianjin": "天津", "shanghai": "上海", "chongqing": "重庆",
		"hebei": "河北", "shanxi": "山西", "liaoning": "辽宁", "jilin": "吉林", "heilongjiang": "黑龙江",
		"jiangsu": "江苏", "zhejiang": "浙江", "anhui": "安徽", "fujian": "福建", "jiangxi": "江西",
		"shandong": "山东", "henan": "河南", "hubei": "湖北", "hunan": "湖南", "guangdong": "广东",
		"hainan": "海南", "sichuan": "四川", "guizhou": "贵州", "yunnan": "云南", "shaanxi": "陕西",
		"gansu": "甘肃", "qinghai": "青海", "taiwan": "台湾", "inner mongolia": "内蒙古", "neimenggu": "内蒙古",
		"guangxi": "广西", "tibet": "西藏", "xizang": "西藏", "ningxia": "宁夏", "xinjiang": "新疆",
		"hong kong": "香港", "hongkong": "香港", "macau": "澳门", "macao": "澳门",
		// 常见城市 → 省份
		"nanjing": "江苏", "suzhou": "江苏", "hangzhou": "浙江", "guangzhou": "广东", "shenzhen": "广东",
		"chengdu": "四川", "wuhan": "湖北", "xian": "陕西", "jinan": "山东", "qingdao": "山东",
		"zhengzhou": "河南", "changsha": "湖南", "fuzhou": "福建", "xiamen": "福建", "hefei": "安徽",
		"shenyang": "辽宁", "dalian": "辽宁", "harbin": "黑龙江", "changchun": "吉林", "kunming": "云南",
		"guiyang": "贵州", "nanning": "广西", "haikou": "海南", "lanzhou": "甘肃", "xining": "青海",
		"yinchuan": "宁夏", "urumqi": "新疆", "lhasa": "西藏", "hohhot": "内蒙古", "taiyuan": "山西",
		"shijiazhuang": "河北", "nanchang": "江西",
	}
	for k, v := range alias {
		if lower == k || strings.Contains(lower, k) {
			return v
		}
	}
	return ""
}

// countryCentroids 常见国家/地区中心坐标（用于攻击飞线）
func countryCentroids() map[string][2]float64 {
	return map[string][2]float64{
		"China": [2]float64{104.1954, 35.8617}, "CN": {104.1954, 35.8617},
		"United States": {-98.5795, 39.8283}, "US": {-98.5795, 39.8283},
		"Russia": {105.3188, 61.5240}, "RU": {105.3188, 61.5240},
		"Bulgaria": {25.4858, 42.7339}, "BG": {25.4858, 42.7339},
		"Germany": {10.4515, 51.1657}, "DE": {10.4515, 51.1657},
		"France": {2.2137, 46.2276}, "FR": {2.2137, 46.2276},
		"United Kingdom": {-3.4359, 55.3781}, "GB": {-3.4359, 55.3781},
		"Netherlands": {5.2913, 52.1326}, "NL": {5.2913, 52.1326},
		"India": {78.9629, 20.5937}, "IN": {78.9629, 20.5937},
		"Japan": {138.2529, 36.2048}, "JP": {138.2529, 36.2048},
		"South Korea": {127.7669, 35.9078}, "KR": {127.7669, 35.9078},
		"Singapore": {103.8198, 1.3521}, "SG": {103.8198, 1.3521},
		"Brazil": {-51.9253, -14.2350}, "BR": {-51.9253, -14.2350},
		"Australia": {133.7751, -25.2744}, "AU": {133.7751, -25.2744},
		"Canada": {-106.3468, 56.1304}, "CA": {-106.3468, 56.1304},
		"Indonesia": {113.9213, -0.7893}, "ID": {113.9213, -0.7893},
		"Vietnam": {108.2772, 14.0583}, "VN": {108.2772, 14.0583},
		"Thailand": {100.9925, 15.8700}, "TH": {100.9925, 15.8700},
		"Malaysia": {101.9758, 4.2105}, "MY": {101.9758, 4.2105},
		"Philippines": {121.7740, 12.8797}, "PH": {121.7740, 12.8797},
		"Turkey": {35.2433, 38.9637}, "TR": {35.2433, 38.9637},
		"Ukraine": {31.1656, 48.3794}, "UA": {31.1656, 48.3794},
		"Poland": {19.1451, 51.9194}, "PL": {19.1451, 51.9194},
		"Italy": {12.5674, 41.8719}, "IT": {12.5674, 41.8719},
		"Spain": {-3.7492, 40.4637}, "ES": {-3.7492, 40.4637},
		"Romania": {24.9668, 45.9432}, "RO": {24.9668, 45.9432},
		"Czechia": {15.4730, 49.8175}, "CZ": {15.4730, 49.8175},
		"Sweden": {18.6435, 60.1282}, "SE": {18.6435, 60.1282},
		"Iran": {53.1814, 32.4279}, "IR": {53.1814, 32.4279},
		"Pakistan": {69.3451, 30.3753}, "PK": {69.3451, 30.3753},
		"Bangladesh": {90.3563, 23.6850}, "BD": {90.3563, 23.6850},
		"Egypt": {30.8025, 26.8206}, "EG": {30.8025, 26.8206},
		"South Africa": {22.9375, -30.5595}, "ZA": {22.9375, -30.5595},
		"Nigeria": {8.6753, 9.0820}, "NG": {8.6753, 9.0820},
		"Argentina": {-63.6167, -38.4161}, "AR": {-63.6167, -38.4161},
		"Mexico": {-102.5528, 23.6345}, "MX": {-102.5528, 23.6345},
		"Kazakhstan": {66.9237, 48.0196}, "KZ": {66.9237, 48.0196},
		"Saudi Arabia": {45.0792, 23.8859}, "SA": {45.0792, 23.8859},
		"United Arab Emirates": {53.8478, 23.4241}, "AE": {53.8478, 23.4241},
		"Israel": {34.8516, 31.0461}, "IL": {34.8516, 31.0461},
		"Taiwan": {120.9605, 23.6978}, "TW": {120.9605, 23.6978},
		"Hong Kong": {114.1694, 22.3193}, "HK": {114.1694, 22.3193},
		"Local": {116.4074, 39.9042},
	}
}

// Realtime 轻量实时快照（供前端 1s 高频轮询）
func (s *Service) Realtime() map[string]interface{} {
	var snap RealtimeSnapshot
	if s.tracker != nil {
		snap = s.tracker.Snapshot(60)
	} else {
		snap = RealtimeSnapshot{Points: []RealtimePoint{}}
	}
	return map[string]interface{}{
		"qps":         snap.QPS,
		"bandwidth":   snap.Bandwidth,
		"points":      snap.Points,
		"generatedAt": s.now().Format("2006-01-02 15:04:05"),
	}
}
