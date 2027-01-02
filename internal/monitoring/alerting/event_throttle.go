package alerting

import (
	"strings"
	"sync"
	"time"
)

// EventThrottle 事件通知频率控制（SL-89）：
// 按 (ruleID, eventType) 维度限制通知频率（档位 10m / 1h / 2h），
// 并支持按规则配置的 EventTypes 过滤（空=全部事件）。
type EventThrottle struct {
	mu       sync.Mutex
	lastSent map[string]time.Time
}

func NewEventThrottle() *EventThrottle {
	return &EventThrottle{lastSent: map[string]time.Time{}}
}

// ShouldNotify 判断某事件是否应发送通知：
//   - eventTypes 非空且不包含事件类型 → false；
//   - 距上次同键通知不足 frequency（分钟，<=0 视为不限频）→ false。
func (t *EventThrottle) ShouldNotify(ruleID, eventType string, eventTypes []string, frequencyMin int, now time.Time) bool {
	et := strings.ToLower(strings.TrimSpace(eventType))
	if len(eventTypes) > 0 {
		found := false
		for _, e := range eventTypes {
			if strings.EqualFold(strings.TrimSpace(e), et) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	key := ruleID + "|" + et
	t.mu.Lock()
	defer t.mu.Unlock()
	if frequencyMin > 0 {
		if last, ok := t.lastSent[key]; ok && now.Sub(last) < time.Duration(frequencyMin)*time.Minute {
			return false
		}
	}
	t.lastSent[key] = now
	return true
}

// Reset 清空限频状态（测试/配置变更）
func (t *EventThrottle) Reset() {
	t.mu.Lock()
	t.lastSent = map[string]time.Time{}
	t.mu.Unlock()
}
