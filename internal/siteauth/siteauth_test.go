package siteauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

func TestSignVerifySession(t *testing.T) {
	secret := "s3cr3t"
	exp := time.Now().Add(time.Hour).Unix()
	tok := SignSession(secret, "alice", exp)
	if u, ok := VerifySession(secret, tok, time.Now()); !ok || u != "alice" {
		t.Fatalf("expected valid session for alice, got %q %v", u, ok)
	}
	if _, ok := VerifySession("wrong", tok, time.Now()); ok {
		t.Fatal("wrong secret must not verify")
	}
	expired := SignSession(secret, "alice", time.Now().Add(-time.Second).Unix())
	if _, ok := VerifySession(secret, expired, time.Now()); ok {
		t.Fatal("expired token must not verify")
	}
}

func TestPathProtectedAndWhitelist(t *testing.T) {
	cfg := &Config{Paths: []string{"/admin", "^/private/.*"}, WhitelistIPs: []string{"10.0.0.1", "192.168.1.0/24"}}
	if !cfg.PathProtected("/admin/users") || !cfg.PathProtected("/private/x") {
		t.Fatal("expected protected paths")
	}
	if cfg.PathProtected("/public") {
		t.Fatal("/public must not be protected")
	}
	full := &Config{}
	if !full.PathProtected("/anything") {
		t.Fatal("empty paths means protect all")
	}
	if !cfg.IPWhitelisted("10.0.0.1") || !cfg.IPWhitelisted("192.168.1.42") || cfg.IPWhitelisted("8.8.8.8") {
		t.Fatal("whitelist matching wrong")
	}
}

func TestConfigValidate(t *testing.T) {
	base := &Config{Mode: ModeForm}
	if err := base.Validate(); err != nil {
		t.Fatalf("form config should validate: %v", err)
	}
	bad := &Config{Mode: "nope"}
	if err := bad.Validate(); err == nil {
		t.Fatal("invalid mode must fail")
	}
	oidc := &Config{Mode: ModeOIDC, OIDC: &OIDCConfig{Provider: "github", ClientID: "x"}}
	if err := oidc.Validate(); err != nil {
		t.Fatalf("github mode needs no issuer: %v", err)
	}
	oidc2 := &Config{Mode: ModeOIDC, OIDC: &OIDCConfig{}}
	if err := oidc2.Validate(); err == nil {
		t.Fatal("oidc without issuer must fail")
	}
	ldap := &Config{Mode: ModeLDAP}
	if err := ldap.Validate(); err == nil {
		t.Fatal("ldap without host must fail")
	}
}

func TestFormLoginFlow(t *testing.T) {
	store := NewMemoryStore()
	hash, _ := HashPassword("pass123")
	cfg := &Config{
		Enabled: true, Mode: ModeForm, SessionSecret: "topsecret", SessionTTLSec: 3600,
		Paths: []string{"/admin"},
		Visitors: []Visitor{
			{Username: "alice", Password: hash, Status: "approved"},
			{Username: "bob", Password: hash, Status: "pending"},
		},
	}
	_ = store.Save("s1", cfg)

	r := gin.New()
	r.Use(Middleware("s1", store))
	r.GET("/admin", func(c *gin.Context) { c.String(200, "secret:"+c.GetString("siteauth_user")) })
	r.GET("/public", func(c *gin.Context) { c.String(200, "public") })

	// 未认证访问受保护路径 -> 返回登录页
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	r.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Sign in") {
		t.Fatalf("expected login page, got %d %s", w.Code, w.Body.String())
	}

	// 公共路径放行
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public", nil))
	if w.Code != 200 || w.Body.String() != "public" {
		t.Fatalf("public path should pass, got %d %s", w.Code, w.Body.String())
	}

	// 错误密码
	form := url.Values{"username": {"alice"}, "password": {"wrong"}}
	req = httptest.NewRequest(http.MethodPost, "/__siteauth/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "Invalid username or password") {
		t.Fatalf("expected invalid login message, got %s", w.Body.String())
	}

	// 待审批用户不得登录
	form = url.Values{"username": {"bob"}, "password": {"pass123"}}
	req = httptest.NewRequest(http.MethodPost, "/__siteauth/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "Invalid username or password") {
		t.Fatalf("pending user must be rejected, got %s", w.Body.String())
	}

	// 正确登录 -> 302 + Set-Cookie
	form = url.Values{"username": {"alice"}, "password": {"pass123"}}
	req = httptest.NewRequest(http.MethodPost, "/__siteauth/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusFound {
		t.Fatalf("expected redirect after login, got %d %s", w.Code, w.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == CookieName() {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing session cookie")
	}

	// 携带 Cookie 访问受保护路径
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(cookie)
	r.ServeHTTP(w, req)
	if w.Code != 200 || w.Body.String() != "secret:alice" {
		t.Fatalf("expected authenticated access, got %d %s", w.Code, w.Body.String())
	}
}

func TestBasicAuthAndWhitelist(t *testing.T) {
	store := NewMemoryStore()
	hash, _ := HashPassword("pw1234")
	_ = store.Save("s2", &Config{Enabled: true, Mode: ModeBasic, SessionSecret: "k", Visitors: []Visitor{{Username: "u", Password: hash, Status: "approved"}}})
	r := gin.New()
	r.Use(Middleware("s2", store))
	r.GET("/x", func(c *gin.Context) { c.String(200, "ok:"+c.GetString("siteauth_user")) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/x", nil)
	req.SetBasicAuth("u", "pw1234")
	r.ServeHTTP(w, req)
	if w.Code != 200 || w.Body.String() != "ok:u" {
		t.Fatalf("basic auth failed: %d %s", w.Code, w.Body.String())
	}
}

func TestSanitizedHidesSecrets(t *testing.T) {
	cfg := &Config{SessionSecret: "s", OIDC: &OIDCConfig{ClientSecret: "cs"}, LDAP: &LDAPConfig{BindPass: "bp"}, Visitors: []Visitor{{Username: "a", Password: "hash", TOTPSecret: "sec"}}}
	cp := cfg.Sanitized()
	if cp.SessionSecret != "" || cp.OIDC.ClientSecret != "" || cp.LDAP.BindPass != "" || cp.Visitors[0].Password != "" || cp.Visitors[0].TOTPSecret != "" {
		t.Fatal("secrets must be stripped")
	}
	// 原配置不受影响
	if cfg.Visitors[0].Password != "hash" {
		t.Fatal("original config must not be mutated")
	}
	b, _ := json.Marshal(cp)
	if strings.Contains(string(b), "hash") || strings.Contains(string(b), "cs") {
		t.Fatal("sanitized json leaked secrets")
	}
}

func TestBERBindEncodingAndResult(t *testing.T) {
	req := berBindRequest("uid=alice,dc=example,dc=com", "secret")
	if len(req) < 10 || req[0] != 0x30 {
		t.Fatalf("bad bind request: %x", req)
	}
	// 构造成功 BindResponse：SEQUENCE{INTEGER 1, [APPLICATION 1]{ENUM 0}}
	resp := []byte{0x30, 0x0c, 0x02, 0x01, 0x01, 0x61, 0x07, 0x0a, 0x01, 0x00, 0x04, 0x00, 0x04, 0x00}
	if !berBindSuccess(resp) {
		t.Fatal("expected successful bind response")
	}
	resp[9] = 49 // invalidCredentials
	if berBindSuccess(resp) {
		t.Fatal("invalid credentials must fail")
	}
}
