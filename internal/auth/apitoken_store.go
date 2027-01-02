package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

// TokenRecord 管理 API Token 记录（SL-86）：支持分级 scope
type TokenRecord struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Hash      string    `json:"hash,omitempty"` // sha256 hex（列表接口不返回）
	Scopes    []string  `json:"scopes"`         // read | ops | admin
	CreatedAt time.Time `json:"created_at"`
}

// 作用域常量
const (
	TokenScopeRead  = "read"  // 仅 GET/HEAD
	TokenScopeOps   = "ops"   // /preheat/* 运维端点 + GET
	TokenScopeAdmin = "admin" // 全部管理 API
)

// ValidateScopes 校验并归一化作用域列表
func ValidateScopes(scopes []string) ([]string, error) {
	if len(scopes) == 0 {
		return nil, errors.New("at least one scope is required (read|ops|admin)")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		s = strings.ToLower(strings.TrimSpace(s))
		switch s {
		case TokenScopeRead, TokenScopeOps, TokenScopeAdmin:
		default:
			return nil, fmt.Errorf("invalid scope %q (read|ops|admin)", s)
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// ScopeAllows 判断 token 作用域是否允许访问 method+path
func ScopeAllows(scopes []string, method, path string) bool {
	isRead := method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
	for _, s := range scopes {
		switch s {
		case TokenScopeAdmin:
			return true
		case TokenScopeRead:
			if isRead {
				return true
			}
		case TokenScopeOps:
			if isRead || strings.HasPrefix(path, "/api/v1/preheat/") {
				return true
			}
		}
	}
	return false
}

// TokenStore API Token 存储接口
type TokenStore interface {
	List() ([]TokenRecord, error)
	Create(name string, scopes []string) (string, *TokenRecord, error)
	Delete(id string) error
	Lookup(raw string) (*TokenRecord, bool)
}

const tokenStoreKey = "system:api:tokens"

// MemoryTokenStore 内存实现（测试）
type MemoryTokenStore struct {
	mu      sync.RWMutex
	records []TokenRecord
}

func NewMemoryTokenStore() *MemoryTokenStore { return &MemoryTokenStore{} }

func (m *MemoryTokenStore) List() ([]TokenRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TokenRecord, 0, len(m.records))
	for _, r := range m.records {
		cp := r
		cp.Hash = ""
		out = append(out, cp)
	}
	return out, nil
}

func (m *MemoryTokenStore) Create(name string, scopes []string) (string, *TokenRecord, error) {
	raw, hash, err := GenerateToken()
	if err != nil {
		return "", nil, err
	}
	rec := TokenRecord{ID: uuid.NewString(), Name: name, Hash: hash, Scopes: scopes, CreatedAt: time.Now()}
	m.mu.Lock()
	m.records = append(m.records, rec)
	m.mu.Unlock()
	cp := rec
	cp.Hash = ""
	return raw, &cp, nil
}

func (m *MemoryTokenStore) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, r := range m.records {
		if r.ID == id {
			m.records = append(m.records[:i], m.records[i+1:]...)
			return nil
		}
	}
	return errors.New("token not found")
}

func (m *MemoryTokenStore) Lookup(raw string) (*TokenRecord, bool) {
	hash := HashToken(raw)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := range m.records {
		if subtleEqual(m.records[i].Hash, hash) {
			cp := m.records[i]
			return &cp, true
		}
	}
	return nil, false
}

func subtleEqual(a, b string) bool {
	if a == "" || b == "" || len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

// RedisTokenStore Redis 实现（key: system:api:tokens JSON 数组）
type RedisTokenStore struct{ client *redis.Client }

func NewRedisTokenStore(client *redis.Client) *RedisTokenStore {
	return &RedisTokenStore{client: client}
}

func (r *RedisTokenStore) load() ([]TokenRecord, error) {
	if r.client == nil {
		return nil, nil
	}
	raw, err := r.client.Get(r.client.Context(), tokenStoreKey).Result()
	if err != nil || raw == "" {
		return nil, nil
	}
	var recs []TokenRecord
	if err := json.Unmarshal([]byte(raw), &recs); err != nil {
		return nil, nil
	}
	return recs, nil
}

func (r *RedisTokenStore) save(recs []TokenRecord) error {
	if r.client == nil {
		return errors.New("token store unavailable")
	}
	b, _ := json.Marshal(recs)
	return r.client.Set(r.client.Context(), tokenStoreKey, string(b), 0).Err()
}

func (r *RedisTokenStore) List() ([]TokenRecord, error) {
	recs, _ := r.load()
	out := make([]TokenRecord, 0, len(recs))
	for _, rec := range recs {
		cp := rec
		cp.Hash = ""
		out = append(out, cp)
	}
	return out, nil
}

func (r *RedisTokenStore) Create(name string, scopes []string) (string, *TokenRecord, error) {
	raw, hash, err := GenerateToken()
	if err != nil {
		return "", nil, err
	}
	rec := TokenRecord{ID: uuid.NewString(), Name: name, Hash: hash, Scopes: scopes, CreatedAt: time.Now()}
	recs, _ := r.load()
	recs = append(recs, rec)
	if err := r.save(recs); err != nil {
		return "", nil, err
	}
	cp := rec
	cp.Hash = ""
	return raw, &cp, nil
}

func (r *RedisTokenStore) Delete(id string) error {
	recs, _ := r.load()
	out := recs[:0]
	found := false
	for _, rec := range recs {
		if rec.ID == id {
			found = true
			continue
		}
		out = append(out, rec)
	}
	if !found {
		return errors.New("token not found")
	}
	return r.save(out)
}

func (r *RedisTokenStore) Lookup(raw string) (*TokenRecord, bool) {
	recs, _ := r.load()
	hash := HashToken(raw)
	for i := range recs {
		if subtleEqual(recs[i].Hash, hash) {
			cp := recs[i]
			return &cp, true
		}
	}
	return nil, false
}

var scopedTokenVerifier func(raw string) ([]string, bool)

// SetScopedTokenVerifier 注入分级 Token 校验器（由 DI 初始化）
func SetScopedTokenVerifier(fn func(raw string) ([]string, bool)) {
	scopedTokenVerifier = fn
}

// VerifyScopedToken 校验分级 Token 并返回作用域
func VerifyScopedToken(raw string) ([]string, bool) {
	if scopedTokenVerifier == nil {
		return nil, false
	}
	return scopedTokenVerifier(raw)
}
