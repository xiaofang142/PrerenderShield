package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"prerender-shield/internal/wafconf"
)

// SL-20：挑战类型支持 js（PoW，默认）/ cookie（JS 计算 cookie）/ math（服务端算术验证码）。
// SL-29：挑战页标题/提示/主题色可由站点配置自定义。

func challengeMode(ext *wafconf.ExtConfig) string {
	if ext != nil && ext.Challenge != nil {
		switch strings.ToLower(strings.TrimSpace(ext.Challenge.Mode)) {
		case "cookie", "math":
			return strings.ToLower(ext.Challenge.Mode)
		case "js":
			return "js"
		}
	}
	return "js"
}

// fnv8 FNV-1a 32 位摘要（与前端 JS 实现一致）
func fnv8(s string) string {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return fmt.Sprintf("%08x", h)
}

// verifyWafChallengeMode 校验请求携带的挑战凭证（PoW cookie 或 cookie 模式凭证）
func verifyWafChallengeMode(r *http.Request, siteID, mode string, now time.Time) bool {
	if verifyWafChallenge(r, siteID, now) {
		return true
	}
	if mode != "cookie" {
		return false
	}
	ck, err := r.Cookie(wafChallengeCookie)
	if err != nil || ck.Value == "" {
		return false
	}
	parts := strings.SplitN(ck.Value, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false
	}
	nowUnix := now.Unix()
	if exp < nowUnix-60 || exp > nowUnix+int64(wafChallengeMaxAge.Seconds()) {
		return false
	}
	return strings.EqualFold(parts[1], fnv8(siteID+"|"+parts[0]+"|ck"))
}

// mintChallengeCookieValue 生成一个满足 PoW 前缀的合法 cookie 值（服务端解出算术题后签发）
func mintChallengeCookieValue(siteID string, exp int64) string {
	for n := uint32(0); n < 5_000_000; n++ {
		if strings.HasPrefix(wafChallengeHash(siteID, exp, n), wafChallengePrefix) {
			return fmt.Sprintf("%d.%d", exp, n)
		}
	}
	return ""
}

func challengeTitle(ext *wafconf.ExtConfig) string {
	if ext != nil && ext.Challenge != nil && strings.TrimSpace(ext.Challenge.Title) != "" {
		return ext.Challenge.Title
	}
	return "Checking your browser…"
}

func challengeMessage(ext *wafconf.ExtConfig) string {
	if ext != nil && ext.Challenge != nil && strings.TrimSpace(ext.Challenge.Message) != "" {
		return ext.Challenge.Message
	}
	return "Verifying your request, please wait."
}

func challengeTheme(ext *wafconf.ExtConfig) string {
	if ext != nil && ext.Challenge != nil && strings.TrimSpace(ext.Challenge.ThemeColor) != "" {
		return ext.Challenge.ThemeColor
	}
	return "#0d1117"
}

// mathChallengeToken 生成算术验证 token：exp.answer.hmac16
func mathChallengeToken(siteID string, exp int64, answer int) string {
	mac := hmac.New(sha256.New, []byte(siteID))
	mac.Write([]byte(fmt.Sprintf("%d|%d", exp, answer)))
	sig := hex.EncodeToString(mac.Sum(nil))[:16]
	return fmt.Sprintf("%d.%d.%s", exp, answer, sig)
}

func parseMathToken(siteID, token string, now time.Time) (answer int, ok bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, false
	}
	exp, err1 := strconv.ParseInt(parts[0], 10, 64)
	ans, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, false
	}
	nowUnix := now.Unix()
	if exp < nowUnix-60 || exp > nowUnix+7200 {
		return 0, false
	}
	if !hmac.Equal([]byte(parts[2]), []byte(strings.Split(mathChallengeToken(siteID, exp, ans), ".")[2])) {
		return 0, false
	}
	return ans, true
}

// trySolveMathChallenge 处理数学验证码表单提交：
//   - 通过：写入合法挑战 cookie，返回 pass=true（调用方放行/继续）；
//   - 失败或首次访问：已输出响应，返回 pass=false（调用方直接 return）。
func trySolveMathChallenge(c *gin.Context, siteID string, ext *wafconf.ExtConfig, now time.Time) (pass bool) {
	if c.Request.Method == http.MethodPost {
		token := c.PostForm("__ps_math_token")
		submitted := strings.TrimSpace(c.PostForm("__ps_math_answer"))
		if token != "" && submitted != "" {
			if ans, ok := parseMathToken(siteID, token, now); ok {
				if v, err := strconv.Atoi(submitted); err == nil && v == ans {
					exp := now.Unix() + int64(wafChallengeTTL.Seconds())
					if val := mintChallengeCookieValue(siteID, exp); val != "" {
						http.SetCookie(c.Writer, &http.Cookie{
							Name: wafChallengeCookie, Value: val, Path: "/",
							MaxAge: int(wafChallengeTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode,
						})
					}
					c.Header("Location", c.Request.URL.RequestURI())
					c.AbortWithStatus(http.StatusSeeOther)
					return false
				}
			}
			c.Header("Cache-Control", "no-store")
			c.Data(http.StatusForbidden, "text/html; charset=utf-8", []byte(mathChallengePage(siteID, ext, now, "Incorrect answer, please try again.")))
			c.Abort()
			return false
		}
	}
	return false
}

func mathChallengePage(siteID string, ext *wafconf.ExtConfig, now time.Time, errMsg string) string {
	// 题面由时间片决定（同 token 生命周期内稳定）
	a := int(now.Unix()%7) + 3
	b := int((now.Unix()/3)%5) + 2
	if h := int(now.Unix() % 2); h == 0 {
		a, b = b, a
	}
	exp := now.Unix() + int64(wafChallengeTTL.Seconds())
	token := mathTokenEscape(mathChallengeToken(siteID, exp, a+b))
	title := html.EscapeString(challengeTitle(ext))
	msg := html.EscapeString(challengeMessage(ext))
	errHTML := ""
	if errMsg != "" {
		errHTML = `<p style="color:#f87171">` + html.EscapeString(errMsg) + `</p>`
	}
	return fmt.Sprintf(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="robots" content="noindex">
<title>%s</title><style>body{font-family:system-ui,sans-serif;background:%s;color:#e6edf3;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}main{text-align:center;max-width:360px}p{opacity:.8}input[type=number]{width:120px;padding:8px;font-size:18px;margin:8px}button{padding:8px 20px;font-size:16px;cursor:pointer}</style>
</head><body><main><h1>%s</h1><p>%s</p>%s
<form method="POST"><input type="hidden" name="__ps_math_token" value="%s"><div style="font-size:26px;margin:12px">%d + %d = ?</div><input type="number" name="__ps_math_answer" required autofocus><button type="submit">Continue</button></form></main></body></html>`,
		title, challengeTheme(ext), title, msg, errHTML, token, a, b)
}

// serveWafChallengeExt 按配置类型输出挑战页（SL-20 / SL-29）
func serveWafChallengeExt(c *gin.Context, siteID, requestID string, ext *wafconf.ExtConfig, now time.Time) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Request-ID", requestID)
	switch challengeMode(ext) {
	case "math":
		c.Data(http.StatusForbidden, "text/html; charset=utf-8", []byte(mathChallengePage(siteID, ext, now, "")))
	case "cookie":
		page := strings.ReplaceAll(cookieChallengePage, "{{SITE_ID}}", jsStringEscape(siteID))
		page = strings.ReplaceAll(page, "{{COOKIE}}", wafChallengeCookie)
		page = strings.ReplaceAll(page, "{{TTL}}", strconv.Itoa(int(wafChallengeTTL.Seconds())))
		page = strings.ReplaceAll(page, "{{TITLE}}", html.EscapeString(challengeTitle(ext)))
		page = strings.ReplaceAll(page, "{{MESSAGE}}", html.EscapeString(challengeMessage(ext)))
		page = strings.ReplaceAll(page, "{{THEME}}", challengeTheme(ext))
		c.Data(http.StatusForbidden, "text/html; charset=utf-8", []byte(page))
	default:
		page := strings.ReplaceAll(wafChallengePage, "{{SITE_ID}}", jsStringEscape(siteID))
		page = strings.ReplaceAll(page, "{{PREFIX}}", wafChallengePrefix)
		page = strings.ReplaceAll(page, "{{COOKIE}}", wafChallengeCookie)
		page = strings.ReplaceAll(page, "{{TTL}}", strconv.Itoa(int(wafChallengeTTL.Seconds())))
		page = strings.ReplaceAll(page, "{{TITLE}}", html.EscapeString(challengeTitle(ext)))
		page = strings.ReplaceAll(page, "{{MESSAGE}}", html.EscapeString(challengeMessage(ext)))
		c.Data(http.StatusForbidden, "text/html; charset=utf-8", []byte(page))
	}
}

// serveWafChallenge 保持向后兼容（默认 js 模式）
func serveWafChallengeCompat(c *gin.Context, siteID, requestID string) {
	serveWafChallengeExt(c, siteID, requestID, nil, time.Now())
}

const cookieChallengePage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="robots" content="noindex">
<title>{{TITLE}}</title>
<style>body{font-family:system-ui,-apple-system,sans-serif;background:{{THEME}};color:#e6edf3;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}main{text-align:center}p{opacity:.75}</style>
</head><body><main><h1>{{TITLE}}</h1><p>{{MESSAGE}}</p></main>
<script>
(function () {
  var site = "{{SITE_ID}}", cookie = "{{COOKIE}}", ttl = {{TTL}};
  var exp = Math.floor(Date.now() / 1000) + ttl;
  var s = site + "|" + exp + "|ck", h = 2166136261 >>> 0;
  for (var i = 0; i < s.length; i++) { h ^= s.charCodeAt(i); h = Math.imul(h, 16777619) >>> 0; }
  document.cookie = cookie + "=" + exp + "." + ("00000000" + h.toString(16)).slice(-8) + "; path=/; max-age=" + ttl + "; SameSite=Lax";
  location.reload();
})();
</script></body></html>`

// mathTokenEscape 仅保留数字、字母、点与连字符（token 形如 exp.ans.hmac）
func mathTokenEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '.' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
