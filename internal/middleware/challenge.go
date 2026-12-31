package middleware

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// WAF 人机挑战（轻量级 JS 工作量证明，无状态）：
//   - 命中 challenge 动作且未携带有效凭证时，返回一段 HTML + JS
//   - 浏览器执行 JS 暴力搜索 nonce，使 FNV-1a(siteID|exp|nonce) 以 "0000" 开头
//   - 解出后写入 __ps_challenge=exp.nonce cookie 并刷新，服务端同算法校验
//
// 说明：这是给自动化脚本增加成本的最小实现，不替代完整的人机验证产品。
const (
	wafChallengeCookie = "__ps_challenge"
	wafChallengePrefix = "0000"
	wafChallengeTTL    = time.Hour
	wafChallengeMaxAge = 8 * time.Hour
)

// wafChallengeHash 计算挑战摘要（FNV-1a 32 位，与前端 JS 实现保持一致）
func wafChallengeHash(siteID string, exp int64, nonce uint32) string {
	s := fmt.Sprintf("%s|%d|%d", siteID, exp, nonce)
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return fmt.Sprintf("%08x", h)
}

// verifyWafChallenge 校验请求携带的挑战凭证是否有效
func verifyWafChallenge(r *http.Request, siteID string, now time.Time) bool {
	c, err := r.Cookie(wafChallengeCookie)
	if err != nil || c.Value == "" {
		return false
	}
	parts := strings.SplitN(c.Value, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false
	}
	nonce, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil {
		return false
	}
	nowUnix := now.Unix()
	if exp < nowUnix-60 || exp > nowUnix+int64(wafChallengeMaxAge.Seconds()) {
		return false
	}
	return strings.HasPrefix(wafChallengeHash(siteID, exp, uint32(nonce)), wafChallengePrefix)
}

// serveWafChallenge 返回人机挑战页面（拦截型响应）
func serveWafChallenge(c *gin.Context, siteID, requestID string) {
	page := strings.ReplaceAll(wafChallengePage, "{{SITE_ID}}", jsStringEscape(siteID))
	page = strings.ReplaceAll(page, "{{PREFIX}}", wafChallengePrefix)
	page = strings.ReplaceAll(page, "{{COOKIE}}", wafChallengeCookie)
	page = strings.ReplaceAll(page, "{{TTL}}", strconv.Itoa(int(wafChallengeTTL.Seconds())))
	c.Header("Cache-Control", "no-store")
	c.Header("X-Request-ID", requestID)
	c.Data(http.StatusForbidden, "text/html; charset=utf-8", []byte(page))
}

// jsStringEscape 仅保留安全字符，避免把站点 ID 注入到内联脚本
func jsStringEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

const wafChallengePage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="robots" content="noindex">
<title>Checking your browser…</title>
<style>body{font-family:system-ui,-apple-system,sans-serif;background:#0d1117;color:#e6edf3;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}main{text-align:center}p{opacity:.75}</style>
</head><body><main><h1>Checking your browser…</h1><p>Verifying your request, please wait.</p></main>
<script>
(function () {
  var site = "{{SITE_ID}}", prefix = "{{PREFIX}}", cookie = "{{COOKIE}}", ttl = {{TTL}};
  var exp = Math.floor(Date.now() / 1000) + ttl;
  function hash(exp, n) {
    var s = site + "|" + exp + "|" + n, h = 2166136261 >>> 0;
    for (var i = 0; i < s.length; i++) {
      h ^= s.charCodeAt(i);
      h = Math.imul(h, 16777619) >>> 0;
    }
    return ("00000000" + h.toString(16)).slice(-8);
  }
  for (var n = 0; n < 5000000; n++) {
    if (hash(exp, n).indexOf(prefix) === 0) {
      document.cookie = cookie + "=" + exp + "." + n + "; path=/; max-age=" + ttl + "; SameSite=Lax";
      location.reload();
      return;
    }
  }
  document.querySelector("p").textContent = "Verification failed, please refresh.";
})();
</script></body></html>`
