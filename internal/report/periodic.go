package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"prerender-shield/internal/models"
)

// Store 报告去重/存储所需的最小存储接口（*redis.Client 满足）
type Store interface {
	Get(key string) (string, error)
	Set(key string, value interface{}, expiration time.Duration) error
}

// PeriodicRunner 周报/月报定时生成器（SL-74）
type PeriodicRunner struct {
	Store    Store
	Sites    func() []string
	Fetch    func(siteID string) ([]models.AccessLog, error)
	Webhook  string
	Weekly   bool
	Monthly  bool
	Client   *http.Client
	Now      func() time.Time
	stopCh   chan struct{}
	stopOnce sync.Once
}

func (r *PeriodicRunner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// RunOnce 生成已结束周期（上周/上月）的报告；已生成过则跳过。返回本次生成的报告。
func (r *PeriodicRunner) RunOnce() ([]Report, error) {
	if r.Store == nil || r.Sites == nil || r.Fetch == nil {
		return nil, nil
	}
	now := r.now()
	var out []Report
	for _, period := range []string{"weekly", "monthly"} {
		if period == "weekly" && !r.Weekly {
			continue
		}
		if period == "monthly" && !r.Monthly {
			continue
		}
		start, end, ok := PeriodWindow(period, now)
		if !ok {
			continue
		}
		key := fmt.Sprintf("report:periodic:%s:%s", period, start.Format("2006-01-02"))
		if existing, err := r.Store.Get(key); err == nil && strings.TrimSpace(existing) != "" {
			continue
		}
		var logs []models.AccessLog
		for _, siteID := range r.Sites() {
			siteLogs, err := r.Fetch(siteID)
			if err != nil {
				continue
			}
			logs = append(logs, FilterLogs(siteLogs, start, end)...)
		}
		rep := Generate("overview", "", logs, now)
		rep.Period = period
		if period == "weekly" {
			rep.Title = "WAF 周报"
		} else {
			rep.Title = "WAF 月报"
		}
		rep.Sections = append([]Section{{
			Title: "周期",
			Rows:  [][2]string{{"统计窗口", start.Format("2006-01-02") + " ~ " + end.Format("2006-01-02")}},
		}}, rep.Sections...)
		data, _ := json.Marshal(rep)
		_ = r.Store.Set(key, string(data), 90*24*time.Hour)
		out = append(out, rep)
		r.push(rep, key)
	}
	return out, nil
}

func (r *PeriodicRunner) push(rep Report, key string) {
	if strings.TrimSpace(r.Webhook) == "" {
		return
	}
	body, _ := json.Marshal(map[string]interface{}{
		"event":  "report.periodic",
		"period": rep.Period,
		"key":    key,
		"title":  rep.Title,
		"report": rep,
	})
	client := r.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Post(r.Webhook, "application/json", bytes.NewReader(body))
	if err == nil {
		_ = resp.Body.Close()
	}
}

// Start 启动周期检查（每小时检查一次是否到达周期边界）
func (r *PeriodicRunner) Start() {
	if r == nil {
		return
	}
	r.stopCh = make(chan struct{})
	go func() {
		_, _ = r.RunOnce()
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-r.stopCh:
				return
			case <-t.C:
				_, _ = r.RunOnce()
			}
		}
	}()
}

// Stop 停止周期检查
func (r *PeriodicRunner) Stop() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() {
		if r.stopCh != nil {
			close(r.stopCh)
		}
	})
}
