package alerting

import (
	"testing"
	"time"
)

func TestEventThrottle(t *testing.T) {
	th := NewEventThrottle()
	now := time.Unix(1_800_000_000, 0)
	if !th.ShouldNotify("r1", "attack", []string{"attack", "ban"}, 10, now) {
		t.Fatal("first matching event should notify")
	}
	if th.ShouldNotify("r1", "attack", []string{"attack"}, 10, now.Add(5*time.Minute)) {
		t.Fatal("event within frequency window should be throttled")
	}
	if !th.ShouldNotify("r1", "attack", []string{"attack"}, 10, now.Add(11*time.Minute)) {
		t.Fatal("event after window should notify")
	}
	if th.ShouldNotify("r1", "auth", []string{"attack"}, 0, now.Add(20*time.Minute)) {
		t.Fatal("event type not in filter should not notify")
	}
	// 不同规则独立
	if !th.ShouldNotify("r2", "attack", []string{"attack"}, 10, now) {
		t.Fatal("other rule should notify independently")
	}
	th.Reset()
	if !th.ShouldNotify("r1", "attack", []string{"attack"}, 10, now) {
		t.Fatal("reset failed")
	}
}
