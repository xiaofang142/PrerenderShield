package rulepack

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPackNormalizeAndSignature(t *testing.T) {
	p := Pack{Name: "test", Version: "1.0.0", Level: "strict", Rules: []Rule{{ID: "r1", Pattern: `evil`, Severity: "high"}}}
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	if p.UpdatedAt.IsZero() {
		t.Fatal("UpdatedAt not set")
	}
	sig := p.Sign("secret")
	p.Signature = sig
	if !p.VerifySignature("secret") {
		t.Fatal("valid signature rejected")
	}
	if p.VerifySignature("wrong") {
		t.Fatal("wrong secret accepted")
	}
	bad := Pack{Rules: []Rule{{ID: "x", Pattern: "("}}}
	if err := bad.Normalize(); err == nil {
		t.Fatal("invalid regex accepted")
	}
	dup := Pack{Rules: []Rule{{ID: "a", Pattern: "x"}, {ID: "a", Pattern: "y"}}}
	if err := dup.Normalize(); err == nil {
		t.Fatal("duplicate id accepted")
	}
}

func TestDetectorDetectsStrictRules(t *testing.T) {
	store := NewMemoryStore()
	strict := BuiltinStrict()
	det := NewDetector("s1", store)
	det.SetPack(&strict)
	req := httptest.NewRequest(http.MethodGet, "/?q=${jndi:ldap://x}", nil)
	th, err := det.Detect(req)
	if err != nil || len(th) == 0 {
		t.Fatalf("expected rulepack hit, got %v err=%v", th, err)
	}
	req2 := httptest.NewRequest(http.MethodGet, "/products?page=1", nil)
	th2, _ := det.Detect(req2)
	if len(th2) != 0 {
		t.Fatalf("benign request flagged: %+v", th2)
	}
}

func TestStoreSaveLoadAndFetch(t *testing.T) {
	store := NewMemoryStore()
	p := LoadBuiltinForTest()
	if err := store.Save("s1", &p); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load("s1")
	if err != nil || got == nil || got.Name != p.Name {
		t.Fatalf("load mismatch: %+v err=%v", got, err)
	}

	// 在线更新 + 签名校验
	secret := "topsecret"
	srvPack := Pack{Name: "remote", Version: "2.0.0", Level: "base", Rules: []Rule{{ID: "r1", Pattern: `badword`, Severity: "high"}}}
	if err := srvPack.Normalize(); err != nil {
		t.Fatal(err)
	}
	srvPack.Signature = srvPack.Sign(secret)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Rulepack-Signature", srvPack.Signature)
		_ = json.NewEncoder(w).Encode(srvPack)
	}))
	defer srv.Close()
	gotPack, err := FetchFromURL(srv.Client(), srv.URL, secret)
	if err != nil || gotPack.Name != "remote" {
		t.Fatalf("fetch failed: %v %+v", err, gotPack)
	}
	if _, err := FetchFromURL(srv.Client(), srv.URL, "other"); err == nil {
		t.Fatal("bad signature accepted")
	}
}

func LoadBuiltinForTest() Pack {
	p := BuiltinStrict()
	// 防止时间字段影响断言
	p.UpdatedAt = time.Unix(0, 0).UTC()
	return p
}

var _ = strings.Contains
