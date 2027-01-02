// Package ja4 提取与匹配 TLS 客户端 JA4 指纹（SL-27 / SL-28）。
//
// 指纹来源优先级：
//  1. 上游负载均衡 / 网关传入的 X-JA4 头（可信来源由部署方保证）；
//  2. 本进程 TLS 监听通过 tls.Config.GetConfigForClient 记录的 ClientHello 指纹
//     （按远端 IP 缓存，5 分钟过期）。
//
// 计算遵循 JA4 的基本结构：{t}{版本}{SNI 标识}{密码套件数}{扩展数}{ALPN}_{密码套件哈希}_{扩展哈希}。
// 说明：本实现基于 ClientHelloInfo 字段无法拿到扩展原始顺序，扩展哈希使用字段推导的稳定集合，
// 与官方 JA4 全字段逐字节一致需在具备原始 ClientHello 抓包时启用 ParseClientHello。
package ja4

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	mu       sync.RWMutex
	byIP     = map[string]entry{}
	ja4Re    = regexp.MustCompile(`^[a-z0-9]{10}_[0-9a-f]{12}_[0-9a-f]{12}$`)
	cleanupN int
)

type entry struct {
	fp      string
	expires time.Time
}

// Remember 记录某 IP 的 JA4 指纹（TLS 握手时调用）
func Remember(ip, fp string) {
	if ip == "" || fp == "" {
		return
	}
	mu.Lock()
	byIP[ip] = entry{fp: fp, expires: time.Now().Add(5 * time.Minute)}
	if len(byIP) > 10000 {
		now := time.Now()
		for k, v := range byIP {
			if now.After(v.expires) {
				delete(byIP, k)
			}
		}
	}
	mu.Unlock()
}

// Lookup 按 IP 取已记录的指纹，未命中返回空串
func Lookup(ip string) string {
	mu.RLock()
	e, ok := byIP[ip]
	mu.RUnlock()
	if !ok || time.Now().After(e.expires) {
		return ""
	}
	return e.fp
}

// FromRequest 取请求的 JA4 指纹：优先 X-JA4 头，其次 TLS 握手期记录
func FromRequest(r *http.Request) string {
	if r == nil {
		return ""
	}
	if h := strings.TrimSpace(r.Header.Get("X-JA4")); h != "" && ja4Re.MatchString(h) {
		return h
	}
	if ip := hostOnly(r.RemoteAddr); ip != "" {
		if fp := Lookup(ip); fp != "" {
			return fp
		}
		// 反向代理场景：取 X-Forwarded-For 首地址
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			return Lookup(first)
		}
	}
	return ""
}

func hostOnly(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		return host
	}
	return addr
}

// FromClientHello 由 ClientHelloInfo 推导指纹（TLS 监听侧可获取的全部字段）
func FromClientHello(info *tls.ClientHelloInfo) string {
	if info == nil {
		return ""
	}
	// 版本：取最高支持的 TLS 版本
	ver := "13"
	if len(info.SupportedVersions) > 0 {
		max := uint16(0)
		for _, v := range info.SupportedVersions {
			if v > max {
				max = v
			}
		}
		switch max {
		case tls.VersionTLS13:
			ver = "13"
		case tls.VersionTLS12:
			ver = "12"
		case tls.VersionTLS11:
			ver = "11"
		case tls.VersionTLS10:
			ver = "10"
		}
	} else if info.Conn != nil {
		ver = "12"
	}
	sni := "i"
	if info.ServerName != "" {
		sni = "d"
	}
	alpn := "00"
	if len(info.SupportedProtos) > 0 {
		alpn = firstLast(info.SupportedProtos[0])
	}
	ciphers := make([]string, 0, len(info.CipherSuites))
	for _, c := range info.CipherSuites {
		ciphers = append(ciphers, fmt.Sprintf("%04x", c))
	}
	sort.Strings(ciphers)
	extIDs := deriveExtIDs(info)
	extStrs := make([]string, 0, len(extIDs))
	for _, id := range extIDs {
		extStrs = append(extStrs, fmt.Sprintf("%04x", id))
	}
	fp := fmt.Sprintf("t%s%s%02d%02d%s_%s_%s",
		ver, sni, minInt(len(ciphers), 99), minInt(len(extIDs), 99), alpn,
		sum12(strings.Join(ciphers, ",")), sum12(strings.Join(extStrs, ",")))
	if !ja4Re.MatchString(fp) {
		return ""
	}
	return fp
}

// deriveExtIDs 由 ClientHelloInfo 中可获得的字段推导扩展集合（稳定、排序后用于哈希）
func deriveExtIDs(info *tls.ClientHelloInfo) []uint16 {
	ids := []uint16{}
	if len(info.ServerName) > 0 {
		ids = append(ids, 0x0000) // SNI
	}
	if len(info.SupportedProtos) > 0 {
		ids = append(ids, 0x0010) // ALPN
	}
	if len(info.SupportedPoints) > 0 {
		ids = append(ids, 0x000b) // ec_point_formats
	}
	if len(info.SupportedCurves) > 0 {
		ids = append(ids, 0x000a) // supported_groups
	}
	if len(info.SignatureSchemes) > 0 {
		ids = append(ids, 0x000d) // signature_algorithms
	}
	if len(info.SupportedVersions) > 0 {
		ids = append(ids, 0x002b) // supported_versions
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sum12(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

func firstLast(s string) string {
	if s == "" {
		return "00"
	}
	return string([]byte{s[0]}) + string([]byte{s[len(s)-1]})
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ParseClientHello 从原始 TLS ClientHello（含 5 字节记录头，或直接 handshake 字节）解析 JA4。
// 用于需要逐字节对齐官方 JA4 的部署（如 TLS 终止层前置抓包）。
func ParseClientHello(data []byte) string {
	if len(data) >= 5 && data[0] == 0x16 {
		data = data[5:]
	}
	if len(data) < 4 || data[0] != 0x01 {
		return ""
	}
	p := 4
	if p+34 > len(data) {
		return ""
	}
	legacyVersion := uint16(data[p])<<8 | uint16(data[p+1])
	p += 2 + 32
	if p >= len(data) {
		return ""
	}
	sidLen := int(data[p])
	p += 1 + sidLen
	if p+2 > len(data) {
		return ""
	}
	csLen := int(data[p])<<8 | int(data[p+1])
	p += 2
	if p+csLen > len(data) || csLen%2 != 0 {
		return ""
	}
	var ciphers []string
	for i := 0; i+1 < csLen; i += 2 {
		ciphers = append(ciphers, fmt.Sprintf("%04x", uint16(data[p+i])<<8|uint16(data[p+i+1])))
	}
	// 密码套件哈希：排序后的十六进制列表（JA4 使用排序后连接）
	sortedCiphers := append([]string(nil), ciphers...)
	sort.Strings(sortedCiphers)
	p += csLen
	if p >= len(data) {
		return ""
	}
	compLen := int(data[p])
	p += 1 + compLen
	if p+2 > len(data) {
		return ""
	}
	extLen := int(data[p])<<8 | int(data[p+1])
	p += 2
	end := p + extLen
	if end > len(data) {
		end = len(data)
	}
	var extStrs []string
	var alpn, sni = "00", "i"
	var maxVer uint16 = legacyVersion
	for p+4 <= end {
		typ := uint16(data[p])<<8 | uint16(data[p+1])
		l := int(data[p+2])<<8 | int(data[p+3])
		p += 4
		if p+l > end {
			break
		}
		body := data[p : p+l]
		p += l
		if typ != 0x0000 && typ != 0x0010 {
			extStrs = append(extStrs, fmt.Sprintf("%04x", typ))
		}
		switch typ {
		case 0x0000:
			if len(body) >= 2 {
				sni = "d"
			}
		case 0x0010:
			if len(body) >= 3 {
				// ALPN protocol list: 2 字节长度 + 每项 1 字节长度 + 内容
				off := 2
				if off < len(body) {
					n := int(body[off])
					off++
					if off+n <= len(body) && n > 0 {
						alpn = firstLast(string(body[off : off+n]))
					}
				}
			}
		case 0x002b:
			// supported_versions: 1 字节长度 + 2 字节版本列表
			for i := 1; i+1 < len(body); i += 2 {
				v := uint16(body[i])<<8 | uint16(body[i+1])
				if v > maxVer {
					maxVer = v
				}
			}
		}
	}
	sort.Strings(extStrs)
	jsVer := "10"
	switch {
	case maxVer >= tls.VersionTLS13:
		jsVer = "13"
	case maxVer >= tls.VersionTLS12:
		jsVer = "12"
	case maxVer >= tls.VersionTLS11:
		jsVer = "11"
	}
	fp := fmt.Sprintf("t%s%s%02d%02d%s_%s_%s",
		jsVer, sni, minInt(len(ciphers), 99), minInt(len(extStrs), 99), alpn,
		sum12(strings.Join(sortedCiphers, ",")), sum12(strings.Join(extStrs, ",")))
	if !ja4Re.MatchString(fp) {
		return ""
	}
	return fp
}

// IsValid 校验 JA4 字符串格式
func IsValid(fp string) bool { return ja4Re.MatchString(fp) }

// ParseVersion 提取 JA4 的版本段（如 t13 → 13），用于日志/规则
func ParseVersion(fp string) string {
	if !IsValid(fp) || len(fp) < 4 {
		return ""
	}
	return fp[1:3]
}

var _ = strconv.Itoa
