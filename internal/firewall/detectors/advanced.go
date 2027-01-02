package detectors

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"prerender-shield/internal/firewall/types"
)

// ===== MK-01 恶意文件上传检测 =====

var dangerousUploadExts = map[string]bool{
	".php": true, ".php3": true, ".php4": true, ".php5": true, ".php7": true, ".phtml": true, ".phar": true, ".pht": true,
	".jsp": true, ".jspx": true, ".jspa": true, ".jsw": true, ".jsv": true, ".jspf": true,
	".asp": true, ".aspx": true, ".asa": true, ".asax": true, ".ashx": true, ".asmx": true, ".cer": true,
	".exe": true, ".dll": true, ".bat": true, ".cmd": true, ".ps1": true, ".vbs": true, ".jar": true, ".war": true,
	".sh": true, ".bash": true, ".cgi": true, ".pl": true, ".py": true,
	".htaccess": true, ".user.ini": true,
}

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true}

var scriptMarkers = [][]byte{
	[]byte("<?php"), []byte("<?="), []byte("<%"), []byte("<script"), []byte("#!/bin/"), []byte("#!/usr/bin/"),
	[]byte("eval($_"), []byte("system($_"), []byte("base64_decode($_"),
}

// FileUploadDetector 检测恶意文件上传：危险扩展名、双扩展名、伪造图片魔数、脚本内容。
type FileUploadDetector struct{}

func NewFileUploadDetector() *FileUploadDetector { return &FileUploadDetector{} }
func (d *FileUploadDetector) Name() string       { return "file_upload" }

func (d *FileUploadDetector) Detect(req *http.Request) ([]types.Threat, error) {
	if req == nil || req.MultipartForm == nil || len(req.MultipartForm.File) == 0 {
		return nil, nil
	}
	var threats []types.Threat
	for field, headers := range req.MultipartForm.File {
		for _, fh := range headers {
			name := strings.ToLower(strings.TrimSpace(fh.Filename))
			if name == "" {
				continue
			}
			if strings.ContainsRune(name, 0) {
				threats = append(threats, uploadThreat(field, fh.Filename, "filename contains null byte"))
				continue
			}
			clean := strings.ReplaceAll(name, "\\", "/")
			if i := strings.LastIndex(clean, "/"); i >= 0 {
				clean = clean[i+1:]
			}
			ext := fileExt(clean)
			if dangerousUploadExts[ext] {
				threats = append(threats, uploadThreat(field, fh.Filename, "dangerous extension "+ext))
				continue
			}
			// 双扩展名：a.jpg.php / a.php.jpg
			parts := strings.Split(clean, ".")
			if len(parts) > 2 {
				for _, p := range parts[1 : len(parts)-1] {
					if dangerousUploadExts["."+p] {
						threats = append(threats, uploadThreat(field, fh.Filename, "double extension"))
						break
					}
				}
			}
			// 魔数/内容检查（最多读 512 字节）
			if f, err := fh.Open(); err == nil {
				buf := make([]byte, 512)
				n, _ := f.Read(buf)
				_ = f.Close()
				head := buf[:n]
				low := strings.ToLower(string(head))
				for _, marker := range scriptMarkers {
					if strings.Contains(low, strings.ToLower(string(marker))) {
						threats = append(threats, uploadThreat(field, fh.Filename, "script content in upload"))
						break
					}
				}
				if imageExts[ext] && !looksLikeImage(head) {
					threats = append(threats, uploadThreat(field, fh.Filename, "image extension does not match file content"))
				}
				if len(head) >= 2 && string(head[:2]) == "MZ" && !dangerousUploadExts[ext] {
					threats = append(threats, uploadThreat(field, fh.Filename, "PE executable disguised as safe file"))
				}
			}
		}
	}
	return threats, nil
}

func uploadThreat(field, filename, reason string) types.Threat {
	return types.Threat{
		Type: "malicious_upload", SubType: reason, Severity: "high",
		Message: "malicious file upload: " + reason + " (" + filename + ")",
		RuleID:  "upload-001", RuleName: "Malicious Upload Detection",
		Parameter: field, Value: filename,
	}
}

func fileExt(name string) string {
	if i := strings.LastIndex(name, "."); i >= 0 {
		return name[i:]
	}
	return ""
}

func looksLikeImage(head []byte) bool {
	if len(head) < 4 {
		return false
	}
	// JPEG
	if head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF {
		return true
	}
	// PNG
	if string(head[:4]) == "\x89PNG" {
		return true
	}
	// GIF
	if string(head[:3]) == "GIF" {
		return true
	}
	// WEBP: RIFF....WEBP
	if len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP" {
		return true
	}
	// BMP
	if string(head[:2]) == "BM" {
		return true
	}
	return false
}

// ===== MK-02 请求走私与编码归一化 =====

// SmugglingDetector 检测 CL/TE 冲突、重复/畸形 Content-Length、双重编码绕过。
type SmugglingDetector struct{}

func NewSmugglingDetector() *SmugglingDetector { return &SmugglingDetector{} }
func (d *SmugglingDetector) Name() string      { return "smuggling" }

var doubleEncodedRe = regexp.MustCompile(`(?i)%25(27|22|3c|3e|2f|5c|00|0a|0d|20)`)

func (d *SmugglingDetector) Detect(req *http.Request) ([]types.Threat, error) {
	if req == nil {
		return nil, nil
	}
	var threats []types.Threat
	add := func(rule, msg, val string) {
		threats = append(threats, types.Threat{
			Type: "request_smuggling", SubType: rule, Severity: "high",
			Message: msg, RuleID: rule, RuleName: "Request Smuggling Protection", Value: val,
		})
	}
	clVals := req.Header.Values("Content-Length")
	teVals := req.Header.Values("Transfer-Encoding")
	if len(clVals) > 0 && len(teVals) > 0 {
		add("smuggle-cl-te", "both Content-Length and Transfer-Encoding present", strings.Join(clVals, ","))
	}
	if len(clVals) > 1 {
		first := strings.TrimSpace(clVals[0])
		for _, v := range clVals[1:] {
			if strings.TrimSpace(v) != first {
				add("smuggle-dup-cl", "conflicting Content-Length headers", strings.Join(clVals, ","))
				break
			}
		}
	}
	for _, cl := range clVals {
		if strings.Contains(cl, ",") || !regexp.MustCompile(`^\s*\d+\s*$`).MatchString(cl) {
			add("smuggle-bad-cl", "malformed Content-Length", cl)
		}
	}
	for _, te := range teVals {
		v := strings.ToLower(strings.TrimSpace(te))
		if v != "chunked" && v != "identity" && v != "gzip, chunked" && v != "deflate, chunked" {
			add("smuggle-bad-te", "unsupported/obfuscated Transfer-Encoding", te)
		}
	}
	if req.URL != nil {
		if strings.Contains(strings.ToLower(req.URL.RawQuery), "%00") || strings.Contains(strings.ToLower(req.URL.Path), "%00") {
			add("smuggle-null-byte", "encoded null byte in URL", req.URL.RequestURI())
		}
		if doubleEncodedRe.MatchString(req.URL.RequestURI()) {
			add("smuggle-double-encode", "double-encoded dangerous characters in URL", req.URL.RequestURI())
		}
	}
	for _, vals := range req.Header {
		for _, v := range vals {
			if doubleEncodedRe.MatchString(v) {
				add("smuggle-double-encode", "double-encoded dangerous characters in header", v)
				break
			}
		}
	}
	return threats, nil
}

// ===== MK-03 泄露凭据检测 =====

var credentialPatterns = []struct {
	name string
	re   *regexp.Regexp
	high bool
}{
	{"aws-access-key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`), true},
	{"private-key", regexp.MustCompile(`-----BEGIN (RSA |EC |OPENSSH |DSA |)PRIVATE KEY-----`), true},
	{"github-token", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36}`), true},
	{"slack-token", regexp.MustCompile(`xox[baprs]-[0-9A-Za-z-]{10,}`), true},
	{"google-api-key", regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`), true},
	{"jwt", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`), false},
	{"stripe-secret", regexp.MustCompile(`sk_live_[0-9a-zA-Z]{24,}`), true},
	{"aliyun-access-key", regexp.MustCompile(`LTAI[0-9A-Za-z]{12,20}`), true},
}

var credParamNames = map[string]bool{
	"password": true, "passwd": true, "pwd": true, "pass": true,
	"api_key": true, "apikey": true, "api-key": true, "access_token": true, "secret": true, "token": true,
}

// CredentialLeakDetector 检测 URL/表单中的云密钥、私钥、Token 等泄露凭据。
type CredentialLeakDetector struct{}

func NewCredentialLeakDetector() *CredentialLeakDetector { return &CredentialLeakDetector{} }
func (d *CredentialLeakDetector) Name() string           { return "credential_leak" }

func (d *CredentialLeakDetector) Detect(req *http.Request) ([]types.Threat, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	var threats []types.Threat
	scan := func(param, value string) {
		if value == "" {
			return
		}
		for _, p := range credentialPatterns {
			if p.re.MatchString(value) {
				sev := "medium"
				if p.high {
					sev = "high"
				}
				threats = append(threats, types.Threat{
					Type: "credential_leak", SubType: p.name, Severity: sev,
					Message:   "credential material detected in request: " + p.name,
					Parameter: param, RuleID: "cred-" + p.name, RuleName: "Credential Leak Detection",
					Value: maskSecret(value),
				})
				return
			}
		}
		if credParamNames[strings.ToLower(param)] && len(value) >= 16 && !strings.ContainsAny(value, " \t") {
			threats = append(threats, types.Threat{
				Type: "credential_leak", SubType: "credential-param", Severity: "medium",
				Message:   "sensitive credential parameter in request: " + param,
				Parameter: param, RuleID: "cred-param", RuleName: "Credential Leak Detection",
				Value: maskSecret(value),
			})
		}
	}
	for k, vals := range req.URL.Query() {
		for _, v := range vals {
			scan(k, v)
		}
	}
	for k, vals := range req.PostForm {
		for _, v := range vals {
			scan(k, v)
		}
	}
	for k, vals := range req.Form {
		for _, v := range vals {
			scan(k, v)
		}
	}
	return threats, nil
}

func maskSecret(v string) string {
	if len(v) <= 8 {
		return "***"
	}
	return v[:4] + "***" + v[len(v)-4:]
}

// ===== SL-51 API 格式异常检测 =====

// APIFormatDetector 检测 JSON 解析失败、Content-Type 与体不符、嵌套过深、非法 UTF-8。
type APIFormatDetector struct{}

func NewAPIFormatDetector() *APIFormatDetector { return &APIFormatDetector{} }
func (d *APIFormatDetector) Name() string      { return "api_format" }

func (d *APIFormatDetector) Detect(req *http.Request) ([]types.Threat, error) {
	if req == nil {
		return nil, nil
	}
	var threats []types.Threat
	ct := strings.ToLower(req.Header.Get("Content-Type"))
	body, _ := FormBodyString(req)
	if body != "" && !utf8.ValidString(body) {
		threats = append(threats, types.Threat{
			Type: "api_format", SubType: "invalid_utf8", Severity: "medium",
			Message: "request body is not valid UTF-8", RuleID: "api-format-utf8", RuleName: "API Format Anomaly",
		})
	}
	trimmed := strings.TrimSpace(body)
	looksJSON := (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && strings.HasSuffix(trimmed, "}") || strings.HasSuffix(trimmed, "]")
	if strings.Contains(ct, "application/json") && trimmed != "" {
		var v interface{}
		if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
			threats = append(threats, types.Threat{
				Type: "api_format", SubType: "invalid_json", Severity: "high",
				Message: "Content-Type is JSON but body is malformed", RuleID: "api-format-json", RuleName: "API Format Anomaly",
			})
		} else if depth, ok := jsonDepth(trimmed); ok && depth > 32 {
			threats = append(threats, types.Threat{
				Type: "api_format", SubType: "deep_json", Severity: "high",
				Message: "JSON nesting too deep", RuleID: "api-format-depth", RuleName: "API Format Anomaly",
			})
		}
	} else if looksJSON && trimmed != "" && !strings.Contains(ct, "json") {
		detail := ""
		if len(trimmed) > 64 {
			detail = trimmed[:64]
		} else {
			detail = trimmed
		}
		threats = append(threats, types.Threat{
			Type: "api_format", SubType: "content_type_mismatch", Severity: "low",
			Message: "JSON body sent with non-JSON Content-Type", Value: detail,
			RuleID: "api-format-ct", RuleName: "API Format Anomaly",
		})
	}
	return threats, nil
}

func jsonDepth(s string) (int, bool) {
	depth, max := 0, 0
	inStr, esc := false, false
	for _, r := range s {
		if inStr {
			if esc {
				esc = false
				continue
			}
			if r == '\\' {
				esc = true
			} else if r == '"' {
				inStr = false
			}
			continue
		}
		switch r {
		case '"':
			inStr = true
		case '{', '[':
			depth++
			if depth > max {
				max = depth
			}
		case '}', ']':
			depth--
		}
	}
	return max, depth == 0
}
