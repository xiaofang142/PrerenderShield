package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRBACMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	run := func(role, method, path string) int {
		r := gin.New()
		r.Use(func(c *gin.Context) { c.Set("role", role); c.Next() }, RBACMiddleware())
		r.Any(path, func(c *gin.Context) { c.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		r.ServeHTTP(w, req)
		return w.Code
	}
	if code := run(RoleViewer, http.MethodGet, "/api/v1/sites"); code != 200 {
		t.Fatalf("viewer GET = %d", code)
	}
	if code := run(RoleViewer, http.MethodPost, "/api/v1/sites"); code != 403 {
		t.Fatalf("viewer POST = %d", code)
	}
	if code := run(RoleOperator, http.MethodPost, "/api/v1/sites"); code != 200 {
		t.Fatalf("operator POST sites = %d", code)
	}
	if code := run(RoleOperator, http.MethodPost, "/api/v1/users"); code != 403 {
		t.Fatalf("operator users = %d", code)
	}
	if code := run(RoleAdmin, http.MethodPost, "/api/v1/users"); code != 200 {
		t.Fatalf("admin users = %d", code)
	}
	if RoleForUsername("nobody") != "" {
		t.Fatal("missing user must return empty role")
	}
	if NormalizeRole("") != RoleAdmin || NormalizeRole("superuser") != RoleViewer {
		t.Fatal("role normalization wrong")
	}
}

func TestLoginCaptcha(t *testing.T) {
	c := NewLoginCaptcha(3)
	key := "1.2.3.4|admin"
	if c.Required(key) {
		t.Fatal("captcha required before failures")
	}
	c.RecordFailure(key)
	c.RecordFailure(key)
	c.RecordFailure(key)
	if !c.Required(key) {
		t.Fatal("captcha should be required after 3 failures")
	}
	id, _ := c.Generate()
	if c.Verify(id, "not-a-number") {
		t.Fatal("non-numeric answer accepted")
	}
	id2, _ := c.Generate()
	// 找到正确答案：通过 Generate 的 id 无法直接读答案，改用暴力验证小范围 0..20
	okAnswer := ""
	for a := 0; a <= 20; a++ {
		if c.Verify(id2, itoa(a)) {
			okAnswer = itoa(a)
			break
		}
	}
	if okAnswer == "" {
		t.Fatal("no valid answer in 0..20")
	}
	// 一次性：再次使用同 id 必须失败
	if c.Verify(id2, okAnswer) {
		t.Fatal("captcha reused")
	}
	c.Clear(key)
	if c.Required(key) {
		t.Fatal("clear did not reset")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

func TestTokenStoreAndScopes(t *testing.T) {
	st := NewMemoryTokenStore()
	raw, rec, err := st.Create("ci", []string{TokenScopeRead})
	if err != nil || raw == "" || rec == nil || rec.Hash != "" {
		t.Fatalf("create failed: %v %+v", err, rec)
	}
	if got, ok := st.Lookup(raw); !ok || got.Name != "ci" {
		t.Fatal("lookup failed")
	}
	if _, ok := st.Lookup("pst_wrong"); ok {
		t.Fatal("wrong token accepted")
	}
	list, _ := st.List()
	if len(list) != 1 || list[0].Hash != "" {
		t.Fatalf("list leaked hash or wrong: %+v", list)
	}
	if !ScopeAllows([]string{TokenScopeRead}, "GET", "/api/v1/sites") {
		t.Fatal("read scope should allow GET")
	}
	if ScopeAllows([]string{TokenScopeRead}, "POST", "/api/v1/sites") {
		t.Fatal("read scope allowed POST")
	}
	if !ScopeAllows([]string{TokenScopeOps}, "POST", "/api/v1/preheat/trigger") {
		t.Fatal("ops scope should allow preheat")
	}
	if ScopeAllows([]string{TokenScopeOps}, "POST", "/api/v1/sites") {
		t.Fatal("ops scope allowed non-preheat write")
	}
	if !ScopeAllows([]string{TokenScopeAdmin}, "DELETE", "/api/v1/users/1") {
		t.Fatal("admin scope should allow all")
	}
	if _, err := ValidateScopes([]string{"root"}); err == nil {
		t.Fatal("invalid scope accepted")
	}
	if err := st.Delete(rec.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.Lookup(raw); ok {
		t.Fatal("deleted token still valid")
	}
}
