package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
)

// Encryptor 配置加密器
type Encryptor struct {
	key []byte
}

// NewEncryptor 创建加密器
// 使用 AES-256-GCM 加密
func NewEncryptor(password string) *Encryptor {
	// 使用 SHA-256 生成 32 字节密钥
	hash := sha256.Sum256([]byte(password))
	return &Encryptor{
		key: hash[:],
	}
}

// Encrypt 加密字符串
func (e *Encryptor) Encrypt(plaintext string) (string, error) {
	block, err := aes.NewCipher(e.key)
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create GCM: %w", err)
	}

	nonce := make([]byte, aesGCM.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}

	ciphertext := aesGCM.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.URLEncoding.EncodeToString(ciphertext), nil
}

// Decrypt 解密字符串
func (e *Encryptor) Decrypt(encrypted string) (string, error) {
	ciphertext, err := base64.URLEncoding.DecodeString(encrypted)
	if err != nil {
		return "", fmt.Errorf("decode base64: %w", err)
	}

	block, err := aes.NewCipher(e.key)
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create GCM: %w", err)
	}

	nonceSize := aesGCM.NonceSize()
	if len(ciphertext) < nonceSize {
		return "", fmt.Errorf("ciphertext too short")
	}

	nonce, ciphertext := ciphertext[:nonceSize], ciphertext[nonceSize:]
	plaintext, err := aesGCM.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}

	return string(plaintext), nil
}

// IsEncrypted 检查字符串是否已加密
func (e *Encryptor) IsEncrypted(s string) bool {
	decoded, err := base64.URLEncoding.DecodeString(s)
	if err != nil {
		return false
	}
	return len(decoded) > 12 // GCM nonce size
}

// EncryptedField 加密字段标记
type EncryptedField struct {
	Value     string `yaml:"value" json:"value"`
	Encrypted bool   `yaml:"encrypted" json:"encrypted"`
}

// EncryptConfig 加密配置中的敏感字段
func (e *Encryptor) EncryptConfig(config map[string]interface{}) (map[string]interface{}, error) {
	sensitiveFields := []string{
		"redis_url",
		"redis_password",
		"jwt_secret",
		"acme_email",
		"smtp_password",
		"webhook_secret",
	}

	result := make(map[string]interface{})
	for k, v := range config {
		if str, ok := v.(string); ok {
			shouldEncrypt := false
			for _, field := range sensitiveFields {
				if contains(k, field) {
					shouldEncrypt = true
					break
				}
			}

			if shouldEncrypt && !e.IsEncrypted(str) {
				encrypted, err := e.Encrypt(str)
				if err != nil {
					return nil, fmt.Errorf("encrypt field %s: %w", k, err)
				}
				result[k] = encrypted
				continue
			}
		}
		result[k] = v
	}

	return result, nil
}

// DecryptConfig 解密配置中的敏感字段
func (e *Encryptor) DecryptConfig(config map[string]interface{}) (map[string]interface{}, error) {
	result := make(map[string]interface{})
	for k, v := range config {
		if str, ok := v.(string); ok && e.IsEncrypted(str) {
			decrypted, err := e.Decrypt(str)
			if err != nil {
				return nil, fmt.Errorf("decrypt field %s: %w", k, err)
			}
			result[k] = decrypted
			continue
		}
		result[k] = v
	}

	return result, nil
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsSubstr(s, substr))
}

func containsSubstr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
