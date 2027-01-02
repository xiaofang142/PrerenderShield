// Package proxyproto 实现 HAProxy PROXY protocol v1 的监听包装（SL-68）。
// 当前仅解析 TCP4/TCP6 的 v1 文本头（最大 107 字节 + CRLF）；未启用或来源不在可信列表时原样透传。
package proxyproto

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"strings"
	"time"
)

// Header PROXY protocol v1 解析结果
type Header struct {
	SourceIP   string
	SourcePort string
	DestIP     string
	DestPort   string
}

var errNotProxy = errors.New("not a proxy protocol header")

// ParseV1 解析单行 PROXY 头（不含 CRLF 亦可）
func ParseV1(line string) (*Header, error) {
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "PROXY ") {
		return nil, errNotProxy
	}
	fields := strings.Fields(line)
	if len(fields) < 6 {
		return nil, errNotProxy
	}
	if fields[1] != "TCP4" && fields[1] != "TCP6" {
		return nil, errNotProxy
	}
	return &Header{SourceIP: fields[2], SourcePort: fields[4], DestIP: fields[3], DestPort: fields[5]}, nil
}

// Listener 包装 net.Listener，按配置解析 PROXY protocol v1
type Listener struct {
	net.Listener
	Enabled        bool
	TrustedProxies []string // CIDR/IP 列表；空=不限制来源（仅应在可信网络启用）
}

func (l *Listener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if !l.Enabled {
		return c, nil
	}
	host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	if len(l.TrustedProxies) > 0 && !ipInList(host, l.TrustedProxies) {
		return c, nil
	}
	return &conn{Conn: c, reader: bufio.NewReaderSize(c, 512)}, nil
}

// conn 首次 Read 时读取并剥离 PROXY 头
type conn struct {
	net.Conn
	reader     *bufio.Reader
	parsed     bool
	remoteAddr net.Addr
}

func (c *conn) Read(p []byte) (int, error) {
	if !c.parsed {
		c.parsed = true
		deadline := time.Now().Add(5 * time.Second)
		_ = c.Conn.SetReadDeadline(deadline)
		line, err := c.reader.ReadString('\n')
		_ = c.Conn.SetReadDeadline(time.Time{})
		if err != nil {
			// 首包非完整行：按普通连接数据处理
			return c.reader.Read(p)
		}
		if h, perr := ParseV1(line); perr == nil {
			c.remoteAddr = &net.TCPAddr{IP: net.ParseIP(h.SourceIP), Port: atoi(h.SourcePort)}
		} else {
			// 不是 PROXY 头：把已读内容放回缓冲
			c.reader = bufio.NewReader(ioMultiReader(bytes.NewReader([]byte(line)), c.reader))
		}
	}
	n, err := c.reader.Read(p)
	return n, err
}

func (c *conn) RemoteAddr() net.Addr {
	if c.remoteAddr != nil {
		return c.remoteAddr
	}
	return c.Conn.RemoteAddr()
}

func ioMultiReader(a, b interface{ Read([]byte) (int, error) }) *multiReader {
	return &multiReader{a: a, b: b}
}

type multiReader struct {
	a, b interface{ Read([]byte) (int, error) }
	cur  bool
}

func (m *multiReader) Read(p []byte) (int, error) {
	if !m.cur {
		n, err := m.a.Read(p)
		if n > 0 {
			return n, nil
		}
		if err != nil {
			m.cur = true
		}
	}
	return m.b.Read(p)
}

func atoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return n
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

func ipInList(ip string, list []string) bool {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if strings.Contains(item, "/") {
			if _, n, err := net.ParseCIDR(item); err == nil && n.Contains(parsed) {
				return true
			}
			continue
		}
		if p := net.ParseIP(item); p != nil && p.Equal(parsed) {
			return true
		}
	}
	return false
}
