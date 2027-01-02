package logging

import (
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"prerender-shield/internal/models"
)

// SyslogConfig 日志外推配置（SL-76）
type SyslogConfig struct {
	Enabled  bool   `yaml:"enabled" json:"enabled"`
	Network  string `yaml:"network" json:"network"`   // udp（默认）| tcp
	Addr     string `yaml:"addr" json:"addr"`         // host:port
	Facility int    `yaml:"facility" json:"facility"` // 0..23，默认 16 (local0)
	Tag      string `yaml:"tag" json:"tag"`           // 默认 prerender-shield
}

var syslogState struct {
	mu   sync.RWMutex
	cfg  SyslogConfig
	conn net.Conn
}

// ConfigureSyslog 配置并建立外推连接（地址为空或未启用时关闭）
func ConfigureSyslog(cfg SyslogConfig) error {
	syslogState.mu.Lock()
	defer syslogState.mu.Unlock()
	if syslogState.conn != nil {
		_ = syslogState.conn.Close()
		syslogState.conn = nil
	}
	syslogState.cfg = cfg
	if !cfg.Enabled || strings.TrimSpace(cfg.Addr) == "" {
		return nil
	}
	network := strings.ToLower(strings.TrimSpace(cfg.Network))
	if network == "" {
		network = "udp"
	}
	conn, err := net.DialTimeout(network, cfg.Addr, 3*time.Second)
	if err != nil {
		return err
	}
	syslogState.conn = conn
	return nil
}

// SyslogEnabled 是否配置了外推
func SyslogEnabled() bool {
	syslogState.mu.RLock()
	defer syslogState.mu.RUnlock()
	return syslogState.cfg.Enabled && syslogState.conn != nil
}

// RFC5424 结构：<PRI>1 TIMESTAMP HOST APP-NAME PROCID MSGID STRUCTURED-DATA MSG
// PRI = facility*8 + severity（severity: 0 emerg..7 debug；访问日志用 6 info）
func FormatRFC5424(cfg SyslogConfig, host, tag string, severity int, msgid, msg string) string {
	facility := cfg.Facility
	if facility < 0 || facility > 23 {
		facility = 16
	}
	pri := facility*8 + severity
	if tag == "" {
		tag = "prerender-shield"
	}
	if host == "" {
		host = "-"
	}
	if msgid == "" {
		msgid = "-"
	}
	ts := time.Now().UTC().Format(time.RFC3339)
	return fmt.Sprintf("<%d>1 %s %s %s - %s - %s", pri, ts, host, tag, msgid, msg)
}

// FormatAccessLog 将 WAF 访问日志格式化为一条 syslog 文本
func FormatAccessLog(cfg SyslogConfig, host string, l models.AccessLog) string {
	msg := fmt.Sprintf("site=%s action=%s rule=%s status=%d method=%s path=%s ip=%s ua=%q reason=%q",
		l.SiteID, l.Action, l.RuleID, l.StatusCode, l.Method, l.RequestPath, l.IPAddress, l.UserAgent, l.Reason)
	return FormatRFC5424(cfg, host, cfg.Tag, 6, "waf", msg)
}

// SendSyslogLine 发送一行 syslog（未启用时忽略）
func SendSyslogLine(line string) error {
	syslogState.mu.Lock()
	conn := syslogState.conn
	cfg := syslogState.cfg
	syslogState.mu.Unlock()
	if conn == nil || !cfg.Enabled {
		return nil
	}
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	_, err := conn.Write([]byte(line))
	return err
}

// SendAccessLogSyslog WAF 中间件调用入口（未启用时零开销返回）
func SendAccessLogSyslog(l models.AccessLog) {
	if !SyslogEnabled() {
		return
	}
	syslogState.mu.RLock()
	cfg := syslogState.cfg
	syslogState.mu.RUnlock()
	_ = SendSyslogLine(FormatAccessLog(cfg, "", l))
}
