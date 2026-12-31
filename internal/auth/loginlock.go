package auth

import (
	"fmt"
	"strings"
	"time"

	"prerender-shield/internal/logging"
	"prerender-shield/internal/redis"
)

// LoginProtection 登录暴力破解防护。
// 双层计数（业界共识：单一维度均可被绕过或武器化）：
//   - 组合键 (IP+用户名)：严阈值——阻止针对单一账号的定向爆破，不影响其他来源的合法用户
//   - 纯 IP 计数：松阈值——兜住"一密码喷洒多账号"的分布式绕过
//
// 附带渐进延迟（1s 起指数退避，封顶 MaxDelay）与阶梯封禁。
// 成功登录清空组合计数（Nextcloud 行为：失败历史仅统计真实失败）。
// 键前缀 bf: (brute force)。
type LoginProtection struct {
	redisClient *redis.Client
}

// 登录防护参数（安全默认值，依据 OWASP/Auth0/Nextcloud 调研：窗口 15-30min、
// 组合阈值 8、IP 阈值 30/h、封禁 15-30min、渐进延迟封顶 25s）
const (
	comboThreshold   = 8
	comboWindow      = 15 * time.Minute
	comboBan         = 30 * time.Minute
	ipThreshold      = 30
	ipWindow         = time.Hour
	ipBan            = 15 * time.Minute
	twoFAThreshold   = 10
	twoFAWindow      = 15 * time.Minute
	twoFABan         = 15 * time.Minute
	maxProgressDelay = 25 * time.Second
)

// NewLoginProtection 创建登录防护器；redisClient 为 nil 时全部方法退化为 no-op（零 Redis 部署兼容）
func NewLoginProtection(redisClient *redis.Client) *LoginProtection {
	return &LoginProtection{redisClient: redisClient}
}

// sanitizeKeyPart 键段净化：截断 + 剔除分隔符与控制字符，防键注入/超长键
func sanitizeKeyPart(s string) string {
	if len(s) > 64 {
		s = s[:64]
	}
	var b strings.Builder
	for _, r := range s {
		if r == ':' || r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func comboKey(ip, username string) string {
	return fmt.Sprintf("bf:login:combo:%s:%s", sanitizeKeyPart(ip), sanitizeKeyPart(username))
}

func ipKey(ip string) string { return "bf:login:ip:" + sanitizeKeyPart(ip) }

func twoFAUidKey(uid string) string { return "bf:2fa:uid:" + sanitizeKeyPart(uid) }

func twoFAIPKey(ip string) string { return "bf:2fa:ip:" + sanitizeKeyPart(ip) }

// isBanned 查询封禁键。返回 (是否封禁, 剩余秒数)
func isBanned(c *redis.Client, banKey string) (bool, int64) {
	if c == nil {
		return false, 0
	}
	if v, _ := c.Get(banKey); v != "" {
		ttl, _ := c.TTL(banKey)
		if ttl < 0 {
			ttl = comboBan
		}
		return true, int64(ttl.Seconds())
	}
	return false, 0
}

// incrCounter 原子计数（首次自增时设置窗口 TTL）
func incrCounter(c *redis.Client, key string, window time.Duration) int64 {
	if c == nil {
		return 0
	}
	n, err := c.Incr(key)
	if err != nil {
		// Redis 故障 fail-open：防护降级但不得阻塞正常登录
		logging.DefaultLogger.Warn("loginlock counter error for %s: %v", key, err)
		return 0
	}
	if n == 1 {
		_ = c.Expire(key, window)
	}
	return n
}

// progressiveDelay 渐进延迟：1s 起指数退避，封顶 maxProgressDelay
func progressiveDelay(failures int64) time.Duration {
	if failures <= 0 {
		return 0
	}
	d := time.Second
	for i := int64(1); i < failures && d < maxProgressDelay; i++ {
		d *= 2
	}
	if d > maxProgressDelay {
		d = maxProgressDelay
	}
	return d
}

// BeforeLogin 登录尝试前检查。返回 (是否被封, Retry-After 秒)。
func (p *LoginProtection) BeforeLogin(ip, username string) (bool, int64) {
	if p == nil || p.redisClient == nil {
		return false, 0
	}
	if banned, retry := isBanned(p.redisClient, comboKey(ip, username)+":ban"); banned {
		return true, retry
	}
	if banned, retry := isBanned(p.redisClient, ipKey(ip)+":ban"); banned {
		return true, retry
	}
	return false, 0
}

// RecordLoginFailure 记录一次登录失败。返回下次请求应附加的延迟（渐进退避）。
func (p *LoginProtection) RecordLoginFailure(ip, username string) time.Duration {
	if p == nil || p.redisClient == nil {
		return 0
	}
	comboN := incrCounter(p.redisClient, comboKey(ip, username), comboWindow)
	ipN := incrCounter(p.redisClient, ipKey(ip), ipWindow)
	if comboN >= comboThreshold {
		_ = p.redisClient.Set(comboKey(ip, username)+":ban", "1", comboBan)
		_ = p.redisClient.Del(comboKey(ip, username))
	}
	if ipN >= ipThreshold {
		_ = p.redisClient.Set(ipKey(ip)+":ban", "1", ipBan)
		_ = p.redisClient.Del(ipKey(ip))
	}
	return progressiveDelay(comboN)
}

// RecordLoginSuccess 成功登录后清空该组合的失败历史（IP 计数保留）
func (p *LoginProtection) RecordLoginSuccess(ip, username string) {
	if p == nil || p.redisClient == nil {
		return
	}
	_ = p.redisClient.Del(comboKey(ip, username))
	_ = p.redisClient.Del(comboKey(ip, username) + ":ban")
}

// Before2FA 第二因子验证前检查。返回 (是否被封, Retry-After 秒)。
func (p *LoginProtection) Before2FA(uid, ip string) (bool, int64) {
	if p == nil || p.redisClient == nil {
		return false, 0
	}
	if banned, retry := isBanned(p.redisClient, twoFAUidKey(uid)+":lock"); banned {
		return true, retry
	}
	if banned, retry := isBanned(p.redisClient, twoFAIPKey(ip)+":ban"); banned {
		return true, retry
	}
	return false, 0
}

// Record2FAFailure 记录一次 TOTP 校验失败。返回本次响应前应附加的延迟。
func (p *LoginProtection) Record2FAFailure(uid, ip string) time.Duration {
	if p == nil || p.redisClient == nil {
		return 0
	}
	uidN := incrCounter(p.redisClient, twoFAUidKey(uid), twoFAWindow)
	ipN := incrCounter(p.redisClient, twoFAIPKey(ip), twoFAWindow)
	if uidN >= twoFAThreshold {
		_ = p.redisClient.Set(twoFAUidKey(uid)+":lock", "1", twoFABan)
		_ = p.redisClient.Del(twoFAUidKey(uid))
	}
	if ipN >= twoFAThreshold {
		_ = p.redisClient.Set(twoFAIPKey(ip)+":ban", "1", twoFABan)
		_ = p.redisClient.Del(twoFAIPKey(ip))
	}
	return progressiveDelay(uidN)
}

// Record2FASuccess 第二因子验证成功后清空计数与竞态窗口内的封禁
func (p *LoginProtection) Record2FASuccess(uid, ip string) {
	if p == nil || p.redisClient == nil {
		return
	}
	_ = p.redisClient.Del(twoFAUidKey(uid))
	_ = p.redisClient.Del(twoFAUidKey(uid) + ":lock")
	_ = p.redisClient.Del(twoFAIPKey(ip))
	_ = p.redisClient.Del(twoFAIPKey(ip) + ":ban")
}
