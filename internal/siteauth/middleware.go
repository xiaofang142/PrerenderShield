package siteauth

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/pquerna/otp/totp"
)

var (
	stateMu     sync.Mutex
	oidcStates  = map[string]oidcState{}
	discoverMu  sync.Mutex
	discoveries = map[string]*oidcDiscovery{}
)

type oidcState struct {
	SiteID string
	Exp    time.Time
}

type oidcDiscovery struct {
	Issuer        string `json:"issuer"`
	AuthEndpoint  string `json:"authorization_endpoint"`
	TokenEndpoint string `json:"token_endpoint"`
	JWKSURI       string `json:"jwks_uri"`
	exp           time.Time
}

type jwksDoc struct {
	Keys []struct {
		Kid string `json:"kid"`
		Kty string `json:"kty"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Middleware 站点认证中间件。未启用/未命中受保护路径/白名单 IP 直接放行。
func Middleware(siteID string, store Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg, err := store.Get(siteID)
		if err != nil || cfg == nil || !cfg.Enabled {
			c.Next()
			return
		}
		path := c.Request.URL.Path
		// 认证端点：由本中间件处理
		switch {
		case path == "/__siteauth/login":
			handleLogin(c, siteID, cfg)
			return
		case path == "/__siteauth/logout":
			clearCookie(c.Writer, cfg)
			c.Redirect(http.StatusFound, "/")
			c.Abort()
			return
		case path == "/__siteauth/oidc/start":
			handleOIDCStart(c, siteID, cfg)
			return
		case path == "/__siteauth/oidc/callback":
			handleOIDCCallback(c, siteID, cfg)
			return
		}

		if !cfg.PathProtected(path) || cfg.IPWhitelisted(c.ClientIP()) {
			c.Next()
			return
		}
		if u := currentUser(c.Request, cfg); u != "" {
			c.Set("siteauth_user", u)
			c.Next()
			return
		}

		switch strings.ToLower(cfg.Mode) {
		case ModeBasic:
			u, p, ok := c.Request.BasicAuth()
			if ok && authenticate(cfg, u, p) {
				setCookie(c.Writer, cfg, u)
				c.Set("siteauth_user", u)
				c.Next()
				return
			}
			c.Header("WWW-Authenticate", `Basic realm="Protected Site"`)
			c.Data(http.StatusUnauthorized, "text/html; charset=utf-8", []byte(unauthorizedPage(cfg)))
			c.Abort()
		case ModeOIDC:
			if cfg.OIDC != nil && cfg.OIDC.Provider == "github" {
				redirectOIDC(c, siteID, cfg, true)
			} else {
				redirectOIDC(c, siteID, cfg, false)
			}
			c.Abort()
		case ModeLDAP:
			if c.Request.Method == http.MethodPost {
				handleLDAPLogin(c, siteID, cfg)
				return
			}
			serveLoginPage(c, cfg, "")
			c.Abort()
		default: // form
			if c.Request.Method == http.MethodPost {
				handleFormLogin(c, siteID, cfg)
				return
			}
			serveLoginPage(c, cfg, "")
			c.Abort()
		}
	}
}

func clearCookie(w http.ResponseWriter, cfg *Config) {
	http.SetCookie(w, &http.Cookie{Name: CookieName(), Value: "", Path: "/", Domain: cfg.CookieDomain, MaxAge: -1, HttpOnly: true})
}

// authenticate 校验用户名密码（访客表，仅 approved 可登录）
func authenticate(cfg *Config, username, password string) bool {
	v := cfg.FindVisitor(username)
	if v == nil || v.Status != "approved" {
		return false
	}
	return VerifyPassword(v.Password, password)
}

func serveLoginPage(c *gin.Context, cfg *Config, errMsg string) {
	title := cfg.LoginTitle
	if title == "" {
		title = "Sign in"
	}
	errHTML := ""
	if errMsg != "" {
		errHTML = `<p style="color:#c0392b">` + htmlEscape(errMsg) + `</p>`
	}
	html := `<!doctype html><html><head><meta charset="utf-8"><title>` + htmlEscape(title) + `</title>
<style>body{font-family:system-ui,sans-serif;background:#f5f6fa;display:flex;align-items:center;justify-content:center;height:100vh;margin:0}
form{background:#fff;padding:28px;border-radius:10px;box-shadow:0 4px 20px rgba(0,0,0,.08);width:320px}
input{width:100%;box-sizing:border-box;padding:10px;margin:8px 0;border:1px solid #dcdde1;border-radius:6px}
button{width:100%;padding:10px;background:#0984e3;color:#fff;border:none;border-radius:6px;cursor:pointer}</style></head>
<body><form method="post" action="/__siteauth/login"><h2>` + htmlEscape(title) + `</h2>` + errHTML +
		`<input name="username" placeholder="Username" autocomplete="username" required>
<input name="password" type="password" placeholder="Password" autocomplete="current-password" required>
<input name="totp" placeholder="TOTP code (if enabled)">
<button type="submit">Sign in</button></form></body></html>`
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(html))
}

func handleLogin(c *gin.Context, siteID string, cfg *Config) {
	if c.Request.Method == http.MethodPost {
		if strings.EqualFold(cfg.Mode, ModeLDAP) {
			handleLDAPLogin(c, siteID, cfg)
			return
		}
		handleFormLogin(c, siteID, cfg)
		return
	}
	serveLoginPage(c, cfg, "")
	c.Abort()
}

func handleFormLogin(c *gin.Context, siteID string, cfg *Config) {
	u := strings.TrimSpace(c.PostForm("username"))
	p := c.PostForm("password")
	code := strings.TrimSpace(c.PostForm("totp"))
	if u == "" || p == "" || !authenticate(cfg, u, p) {
		serveLoginPage(c, cfg, "Invalid username or password")
		c.Abort()
		return
	}
	v := cfg.FindVisitor(u)
	if cfg.TOTPRequired || (v != nil && v.TOTPEnabled) {
		if v == nil || v.TOTPSecret == "" || !totp.Validate(code, v.TOTPSecret) {
			serveLoginPage(c, cfg, "Invalid TOTP code")
			c.Abort()
			return
		}
	}
	setCookie(c.Writer, cfg, u)
	c.Set("siteauth_user", u)
	c.Redirect(http.StatusFound, "/")
	c.Abort()
}

// ---------- LDAP（简单绑定，BER 编解码） ----------

func handleLDAPLogin(c *gin.Context, siteID string, cfg *Config) {
	u := strings.TrimSpace(c.PostForm("username"))
	p := c.PostForm("password")
	if u == "" || p == "" || cfg.LDAP == nil || !ldapBind(cfg.LDAP, u, p) {
		serveLoginPage(c, cfg, "Invalid LDAP credentials")
		c.Abort()
		return
	}
	setCookie(c.Writer, cfg, u)
	c.Set("siteauth_user", u)
	c.Redirect(http.StatusFound, "/")
	c.Abort()
}

func ldapBind(l *LDAPConfig, username, password string) bool {
	host := l.Host
	port := l.Port
	if port == 0 {
		port = 389
		if l.UseTLS {
			port = 636
		}
	}
	timeout := time.Duration(l.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	dialer := &net.Dialer{Timeout: timeout}
	var conn net.Conn
	var err error
	if l.UseTLS {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: host, InsecureSkipVerify: true})
	} else {
		conn, err = dialer.Dial("tcp", addr)
	}
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	dn := strings.ReplaceAll(l.UserDN, "{username}", ldapEscape(username))
	req := berBindRequest(dn, password)
	if _, err := conn.Write(req); err != nil {
		return false
	}
	resp := make([]byte, 1024)
	n, err := conn.Read(resp)
	if err != nil || n < 2 {
		return false
	}
	return berBindSuccess(resp[:n])
}

func berLen(n int) []byte {
	if n < 128 {
		return []byte{byte(n)}
	}
	var buf [4]byte
	i := 4
	for n > 0 {
		i--
		buf[i] = byte(n & 0xff)
		n >>= 8
	}
	out := []byte{0x80 | byte(4-i)}
	return append(out, buf[i:]...)
}

func berTLV(tag byte, val []byte) []byte {
	out := []byte{tag}
	out = append(out, berLen(len(val))...)
	return append(out, val...)
}

func berBindRequest(dn, password string) []byte {
	msgID := berTLV(0x02, []byte{1})
	ver := berTLV(0x02, []byte{3})
	name := berTLV(0x04, []byte(dn))
	pw := berTLV(0x80, []byte(password))
	bind := berTLV(0x60, append(append(ver, name...), pw...))
	return berTLV(0x30, append(msgID, bind...))
}

func berBindSuccess(resp []byte) bool {
	// SEQUENCE { messageID, [APPLICATION 1] { resultCode ENUMERATED, ... } }
	if len(resp) < 2 || resp[0] != 0x30 {
		return false
	}
	pos := 1
	_, n, ok := readBERLen(resp, pos)
	if !ok {
		return false
	}
	pos = n
	// messageID INTEGER
	if pos >= len(resp) || resp[pos] != 0x02 {
		return false
	}
	l, next, ok := readBERLen(resp, pos+1)
	if !ok {
		return false
	}
	pos = next + l
	if pos+2 > len(resp) || resp[pos] != 0x61 {
		return false
	}
	_, next, ok = readBERLen(resp, pos+1)
	if !ok {
		return false
	}
	pos = next
	if pos+2 > len(resp) || resp[pos] != 0x0a {
		return false
	}
	return resp[pos+2] == 0
}

func readBERLen(b []byte, pos int) (int, int, bool) {
	if pos >= len(b) {
		return 0, 0, false
	}
	l := int(b[pos])
	if l&0x80 == 0 {
		return l, pos + 1, true
	}
	n := l & 0x7f
	if n == 0 || n > 3 || pos+1+n > len(b) {
		return 0, 0, false
	}
	val := 0
	for i := 0; i < n; i++ {
		val = val<<8 | int(b[pos+1+i])
	}
	return val, pos + 1 + n, true
}

func ldapEscape(s string) string {
	repl := map[rune]string{'\\': `\5c`, '*': `\2a`, '(': `\28`, ')': `\29`, '\x00': `\00`}
	var sb strings.Builder
	for _, r := range s {
		if v, ok := repl[r]; ok {
			sb.WriteString(v)
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// ---------- OIDC / GitHub ----------

func oidcRedirectURI(cfg *Config, c *gin.Context) string {
	if cfg.OIDC != nil && cfg.OIDC.RedirectURL != "" {
		return cfg.OIDC.RedirectURL
	}
	scheme := "http"
	if c.Request.TLS != nil || c.GetHeader("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + c.Request.Host + "/__siteauth/oidc/callback"
}

func redirectOIDC(c *gin.Context, siteID string, cfg *Config, github bool) {
	if cfg.OIDC == nil {
		c.Data(http.StatusInternalServerError, "text/plain; charset=utf-8", []byte("OIDC not configured"))
		return
	}
	state := randomToken(16)
	stateMu.Lock()
	oidcStates[state] = oidcState{SiteID: siteID, Exp: time.Now().Add(10 * time.Minute)}
	stateMu.Unlock()
	redirectURI := oidcRedirectURI(cfg, c)
	var authURL string
	if github || cfg.OIDC.Provider == "github" {
		q := url.Values{}
		q.Set("client_id", cfg.OIDC.ClientID)
		q.Set("redirect_uri", redirectURI)
		q.Set("scope", "read:user user:email")
		q.Set("state", state)
		authURL = "https://github.com/login/oauth/authorize?" + q.Encode()
	} else {
		disc, err := discover(cfg.OIDC.Issuer)
		if err != nil || disc.AuthEndpoint == "" {
			c.Data(http.StatusBadGateway, "text/plain; charset=utf-8", []byte("OIDC discovery failed"))
			return
		}
		scopes := cfg.OIDC.Scopes
		if len(scopes) == 0 {
			scopes = []string{"openid", "email", "profile"}
		}
		q := url.Values{}
		q.Set("client_id", cfg.OIDC.ClientID)
		q.Set("redirect_uri", redirectURI)
		q.Set("response_type", "code")
		q.Set("scope", strings.Join(scopes, " "))
		q.Set("state", state)
		authURL = disc.AuthEndpoint + "?" + q.Encode()
	}
	c.Redirect(http.StatusFound, authURL)
}

func handleOIDCStart(c *gin.Context, siteID string, cfg *Config) {
	redirectOIDC(c, siteID, cfg, cfg.OIDC != nil && cfg.OIDC.Provider == "github")
	c.Abort()
}

func discover(issuer string) (*oidcDiscovery, error) {
	discoverMu.Lock()
	if d, ok := discoveries[issuer]; ok && time.Now().Before(d.exp) {
		discoverMu.Unlock()
		return d, nil
	}
	discoverMu.Unlock()
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Get(strings.TrimRight(issuer, "/") + "/.well-known/openid-configuration")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var d oidcDiscovery
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		return nil, err
	}
	d.exp = time.Now().Add(10 * time.Minute)
	discoverMu.Lock()
	discoveries[issuer] = &d
	discoverMu.Unlock()
	return &d, nil
}

func handleOIDCCallback(c *gin.Context, siteID string, cfg *Config) {
	if cfg.OIDC == nil {
		c.Data(http.StatusBadRequest, "text/plain; charset=utf-8", []byte("OIDC not configured"))
		c.Abort()
		return
	}
	state := c.Query("state")
	code := c.Query("code")
	stateMu.Lock()
	st, ok := oidcStates[state]
	if ok {
		delete(oidcStates, state)
	}
	stateMu.Unlock()
	if !ok || time.Now().After(st.Exp) || st.SiteID != siteID || code == "" {
		c.Data(http.StatusBadRequest, "text/plain; charset=utf-8", []byte("invalid or expired state"))
		c.Abort()
		return
	}
	redirectURI := oidcRedirectURI(cfg, c)
	var email, sub, name string
	var err error
	if strings.EqualFold(cfg.OIDC.Provider, "github") {
		email, sub, name, err = githubExchange(cfg.OIDC, code, redirectURI)
	} else {
		email, sub, name, err = oidcExchange(cfg.OIDC, code, redirectURI)
	}
	if err != nil {
		c.Data(http.StatusUnauthorized, "text/plain; charset=utf-8", []byte("login failed: "+err.Error()))
		c.Abort()
		return
	}
	if !emailAllowed(cfg.OIDC, email) {
		c.Data(http.StatusForbidden, "text/plain; charset=utf-8", []byte("account not allowed"))
		c.Abort()
		return
	}
	user := email
	if user == "" {
		user = sub
	}
	if user == "" {
		user = name
	}
	if user == "" {
		c.Data(http.StatusUnauthorized, "text/plain; charset=utf-8", []byte("no identity in token"))
		c.Abort()
		return
	}
	// 自动登记为已审批访客（外部 IdP 已认证）
	if v := cfg.FindVisitor(user); v == nil {
		cfg.Visitors = append(cfg.Visitors, Visitor{Username: user, Email: email, Status: "approved", CreatedAt: time.Now()})
		_ = storeForCallback.Save(siteID, cfg)
	}
	setCookie(c.Writer, cfg, user)
	c.Set("siteauth_user", user)
	c.Redirect(http.StatusFound, "/")
	c.Abort()
}

// storeForCallback 在回调自动登记访客时保存配置；由 Middleware 注入（默认空操作）
var storeForCallback Store = noopStore{}

type noopStore struct{}

func (noopStore) Get(string) (*Config, error) { return nil, nil }
func (noopStore) Save(string, *Config) error  { return nil }

// SetCallbackStore 设置回调保存用的存储（由路由装配处注入）
func SetCallbackStore(s Store) {
	if s != nil {
		storeForCallback = s
	}
}

func emailAllowed(o *OIDCConfig, email string) bool {
	if len(o.AllowedEmails) == 0 && len(o.AllowedDomains) == 0 {
		return true
	}
	for _, e := range o.AllowedEmails {
		if strings.EqualFold(e, email) {
			return true
		}
	}
	dom := ""
	if i := strings.LastIndex(email, "@"); i >= 0 {
		dom = strings.ToLower(email[i+1:])
	}
	for _, d := range o.AllowedDomains {
		if strings.EqualFold(strings.TrimPrefix(d, "@"), dom) {
			return true
		}
	}
	return false
}

func oidcExchange(o *OIDCConfig, code, redirectURI string) (email, sub, name string, err error) {
	disc, err := discover(o.Issuer)
	if err != nil {
		return "", "", "", err
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", o.ClientID)
	form.Set("client_secret", o.ClientSecret)
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.PostForm(disc.TokenEndpoint, form)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	var tok struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return "", "", "", err
	}
	if tok.IDToken == "" {
		return "", "", "", fmt.Errorf("no id_token: %s", tok.Error)
	}
	claims, err := verifyIDToken(client, disc, o, tok.IDToken)
	if err != nil {
		return "", "", "", err
	}
	return claims["email"].(string), claims["sub"].(string), claims["name"].(string), nil
}

func verifyIDToken(client *http.Client, disc *oidcDiscovery, o *OIDCConfig, raw string) (map[string]interface{}, error) {
	parser := jwt.NewParser(jwt.WithValidMethods([]string{"RS256", "RS384", "RS512"}), jwt.WithoutClaimsValidation())
	tok, err := parser.Parse(raw, func(t *jwt.Token) (interface{}, error) {
		kid, _ := t.Header["kid"].(string)
		return fetchKey(client, disc.JWKSURI, kid)
	})
	if err != nil {
		return nil, err
	}
	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		return nil, fmt.Errorf("invalid claims")
	}
	exp, _ := claims.GetExpirationTime()
	if exp != nil && time.Now().After(exp.Time) {
		return nil, fmt.Errorf("token expired")
	}
	iss, _ := claims.GetIssuer()
	if iss != "" && !strings.EqualFold(strings.TrimRight(iss, "/"), strings.TrimRight(disc.Issuer, "/")) && !strings.EqualFold(strings.TrimRight(iss, "/"), strings.TrimRight(o.Issuer, "/")) {
		return nil, fmt.Errorf("issuer mismatch")
	}
	if aud, err := claims.GetAudience(); err == nil && len(aud) > 0 {
		found := false
		for _, a := range aud {
			if a == o.ClientID {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("audience mismatch")
		}
	}
	out := map[string]interface{}{"sub": "", "email": "", "name": ""}
	for _, k := range []string{"sub", "email", "name", "preferred_username"} {
		if v, ok := claims[k].(string); ok {
			if k == "preferred_username" && out["name"] == "" {
				out["name"] = v
			} else {
				out[k] = v
			}
		}
	}
	return out, nil
}

func fetchKey(client *http.Client, jwksURI, kid string) (interface{}, error) {
	resp, err := client.Get(jwksURI)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var doc jwksDoc
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return nil, err
	}
	for _, k := range doc.Keys {
		if kid != "" && k.Kid != kid {
			continue
		}
		if k.Kty != "RSA" {
			continue
		}
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil {
			continue
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil {
			continue
		}
		e := 0
		for _, b := range eb {
			e = e<<8 | int(b)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}, nil
	}
	return nil, fmt.Errorf("no matching JWKS key")
}

func githubExchange(o *OIDCConfig, code, redirectURI string) (email, sub, name string, err error) {
	client := &http.Client{Timeout: 8 * time.Second}
	form := url.Values{}
	form.Set("client_id", o.ClientID)
	form.Set("client_secret", o.ClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	req, _ := http.NewRequest(http.MethodPost, "https://github.com/login/oauth/access_token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", "", err
	}
	defer resp.Body.Close()
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return "", "", "", err
	}
	if tok.AccessToken == "" {
		return "", "", "", fmt.Errorf("github oauth failed: %s", tok.Error)
	}
	get := func(u string, out interface{}) error {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		req.Header.Set("Accept", "application/vnd.github+json")
		r, err := client.Do(req)
		if err != nil {
			return err
		}
		defer r.Body.Close()
		return json.NewDecoder(r.Body).Decode(out)
	}
	var user struct {
		Login string `json:"login"`
		Email string `json:"email"`
		Name  string `json:"name"`
		ID    int    `json:"id"`
	}
	if err := get("https://api.github.com/user", &user); err != nil {
		return "", "", "", err
	}
	if user.Email == "" {
		var emails []struct {
			Email   string `json:"email"`
			Primary bool   `json:"primary"`
		}
		if err := get("https://api.github.com/user/emails", &emails); err == nil {
			for _, e := range emails {
				if e.Primary {
					user.Email = e.Email
				}
			}
		}
	}
	if len(o.GitHubOrgs) > 0 {
		var orgs []struct {
			Login string `json:"login"`
		}
		if err := get("https://api.github.com/user/orgs", &orgs); err == nil {
			allowed := false
			for _, org := range orgs {
				for _, want := range o.GitHubOrgs {
					if strings.EqualFold(org.Login, want) {
						allowed = true
					}
				}
			}
			if !allowed {
				return "", "", "", fmt.Errorf("github org not allowed")
			}
		}
	}
	return user.Email, user.Login, user.Name, nil
}

func unauthorizedPage(cfg *Config) string {
	title := cfg.LoginTitle
	if title == "" {
		title = "Authentication required"
	}
	return `<!doctype html><html><head><meta charset="utf-8"><title>` + htmlEscape(title) + `</title></head><body><h1>` + htmlEscape(title) + `</h1><form method="get" action="/__siteauth/oidc/start"><button type="submit">Sign in</button></form></body></html>`
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return r.Replace(s)
}

// 确保 binary 编码被引用（BER 长度多字节场景）
var _ = binary.BigEndian
