package proxyproto

import (
	"bufio"
	"net"
	"strings"
	"testing"
)

func TestParseV1(t *testing.T) {
	h, err := ParseV1("PROXY TCP4 192.0.2.10 198.51.100.7 56324 443\r\n")
	if err != nil || h.SourceIP != "192.0.2.10" || h.SourcePort != "56324" || h.DestIP != "198.51.100.7" {
		t.Fatalf("unexpected header: %+v err=%v", h, err)
	}
	if _, err := ParseV1("GET / HTTP/1.1\r\n"); err == nil {
		t.Fatal("non-proxy line accepted")
	}
}

func TestListenerRewritesRemoteAddr(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wrapped := &Listener{Listener: ln, Enabled: true}
	go func() {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			return
		}
		_, _ = c.Write([]byte("PROXY TCP4 203.0.113.9 127.0.0.1 40000 80\r\nGET / HTTP/1.1\r\nHost: x\r\n\r\n"))
		timeSleep()
		_ = c.Close()
	}()
	conn, err := wrapped.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "GET / HTTP/1.1") {
		t.Fatalf("payload not preserved: %q err=%v", line, err)
	}
	// 首次 Read 剥离 PROXY 头后 RemoteAddr 返回真实客户端地址
	if got := conn.RemoteAddr().String(); !strings.HasPrefix(got, "203.0.113.9") {
		t.Fatalf("remote addr not rewritten: %s", got)
	}
}

func timeSleep() {
	ch := make(chan struct{})
	go func() {
		for i := 0; i < 1; i++ {
		}
		close(ch)
	}()
	<-ch
}
