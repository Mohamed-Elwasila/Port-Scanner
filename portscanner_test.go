package main

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestServiceName(t *testing.T) {
	tests := []struct {
		port int
		want string
	}{
		{22, "ssh"},
		{80, "http"},
		{443, "https"},
		{5432, "postgresql"},
		{12345, "unknown"},
	}
	for _, tt := range tests {
		if got := serviceName(tt.port); got != tt.want {
			t.Errorf("serviceName(%d) = %q, want %q", tt.port, got, tt.want)
		}
	}
}

func TestCleanBanner(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", ""},
		{"ssh greeting", "SSH-2.0-OpenSSH_9.6\r\n", "SSH-2.0-OpenSSH_9.6"},
		{"keeps first line only", "220 mail.example.com ESMTP\r\n250 OK\r\n", "220 mail.example.com ESMTP"},
		{"strips control chars", "\x00\x01hello\x07 world\x7f", "hello world"},
		{"trims whitespace", "   ready   \n", "ready"},
		{"truncates long banners", strings.Repeat("a", 100), strings.Repeat("a", maxBannerLen) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanBanner([]byte(tt.raw)); got != tt.want {
				t.Errorf("cleanBanner(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

// startListener opens a local TCP listener and runs handle on each
// accepted connection. It returns the port it is listening on.
func startListener(t *testing.T, handle func(net.Conn)) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				handle(conn)
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestScanPortOpenWithBanner(t *testing.T) {
	port := startListener(t, func(c net.Conn) {
		c.Write([]byte("SSH-2.0-TestServer\r\n"))
	})

	open, banner := scanPort("127.0.0.1", port, time.Second)
	if !open {
		t.Fatalf("expected port %d to be open", port)
	}
	if banner != "SSH-2.0-TestServer" {
		t.Errorf("banner = %q, want %q", banner, "SSH-2.0-TestServer")
	}
}

func TestScanPortOpenSilent(t *testing.T) {
	// a service that waits for the client to speak first, like HTTP
	port := startListener(t, func(c net.Conn) {
		time.Sleep(2 * bannerTimeout)
	})

	open, banner := scanPort("127.0.0.1", port, time.Second)
	if !open {
		t.Fatalf("expected port %d to be open", port)
	}
	if banner != "" {
		t.Errorf("banner = %q, want empty", banner)
	}
}

func TestScanPortClosed(t *testing.T) {
	// grab a free port, then close it so nothing is listening there
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	if open, _ := scanPort("127.0.0.1", port, time.Second); open {
		t.Errorf("expected port %d to be closed", port)
	}
}

func TestCleanBannerKeepsCharactersWhole(t *testing.T) {
	got := cleanBanner([]byte("a" + strings.Repeat("é", 60)))
	if strings.ContainsRune(got, '\uFFFD') || !strings.HasSuffix(got, "é...") {
		t.Errorf("banner was cut in the middle of a character: %q", got)
	}
}
