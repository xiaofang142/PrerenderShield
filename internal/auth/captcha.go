package auth

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LoginCaptcha 登录图形/算术验证码（SL-84）：连续失败达到阈值后要求回答算术题。
// 以内存存储（单实例控制台场景），一次性使用、3 分钟过期。
type LoginCaptcha struct {
	mu        sync.Mutex
	items     map[string]captchaItem
	failures  map[string]int
	threshold int
}

type captchaItem struct {
	answer  int
	expires time.Time
}

// NewLoginCaptcha 创建验证码校验器（threshold<=0 时默认 3 次失败后启用）
func NewLoginCaptcha(threshold int) *LoginCaptcha {
	if threshold <= 0 {
		threshold = 3
	}
	return &LoginCaptcha{items: map[string]captchaItem{}, failures: map[string]int{}, threshold: threshold}
}

// Generate 生成一道加法题，返回 (id, question)
func (c *LoginCaptcha) Generate() (string, string) {
	a := randInt(1, 9)
	b := randInt(1, 9)
	// 偶尔用减法保证答案为非负，简单够用
	var question string
	ans := a + b
	if a > b && randInt(0, 1) == 0 {
		question = fmt.Sprintf("%d - %d = ?", a, b)
		ans = a - b
	} else {
		question = fmt.Sprintf("%d + %d = ?", a, b)
	}
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	id := hex.EncodeToString(buf)
	c.mu.Lock()
	c.cleanupLocked()
	c.items[id] = captchaItem{answer: ans, expires: time.Now().Add(3 * time.Minute)}
	c.mu.Unlock()
	return id, question
}

func randInt(min, max int) int {
	buf := make([]byte, 1)
	_, _ = rand.Read(buf)
	return min + int(buf[0])%(max-min+1)
}

func (c *LoginCaptcha) cleanupLocked() {
	now := time.Now()
	for k, v := range c.items {
		if now.After(v.expires) {
			delete(c.items, k)
		}
	}
}

// Verify 校验验证码（一次性，校验后删除）
func (c *LoginCaptcha) Verify(id, answer string) bool {
	id = strings.TrimSpace(id)
	ans, err := strconv.Atoi(strings.TrimSpace(answer))
	if id == "" || err != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.items[id]
	if !ok || time.Now().After(item.expires) {
		delete(c.items, id)
		return false
	}
	if item.answer != ans {
		// 答错不消耗题目（允许重试），仍受 3 分钟有效期约束
		return false
	}
	delete(c.items, id)
	return true
}

// RecordFailure 记录一次登录失败；返回当前失败次数
func (c *LoginCaptcha) RecordFailure(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures[key]++
	return c.failures[key]
}

// Clear 登录成功后清空失败计数
func (c *LoginCaptcha) Clear(key string) {
	c.mu.Lock()
	delete(c.failures, key)
	c.mu.Unlock()
}

// Required 是否要求验证码（失败次数达到阈值）
func (c *LoginCaptcha) Required(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failures[key] >= c.threshold
}
