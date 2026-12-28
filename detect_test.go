package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIdentifyGreeting(t *testing.T) {
	tests := []struct {
		reply, name, banner string
	}{
		{"SSH-2.0-OpenSSH_9.6\r\n", "ssh", "SSH-2.0-OpenSSH_9.6"},
		{"220 mail.example.com ESMTP Postfix\r\n", "smtp", "220 mail.example.com ESMTP Postfix"},
		{"220 (vsFTPd 3.0.5)\r\n", "ftp", "220 (vsFTPd 3.0.5)"},
		{"+OK ready\r\n", "pop3", "+OK ready"},
		{"* OK IMAP4rev1\r\n", "imap", "* OK IMAP4rev1"},
		{"RFB 003.008\n", "vnc", "RFB 003.008"},
		{"J\x00\x00\x00\n8.4.3\x00rest", "mysql", "8.4.3"},
		{"Y\x00\x00\x00\n11.4.2-MariaDB\x00rest", "mariadb", "11.4.2-MariaDB"},
		{"hello\r\n", "", "hello"},
	}
	for _, tt := range tests {
		if name, banner := identifyGreeting([]byte(tt.reply)); name != tt.name || banner != tt.banner {
			t.Errorf("identifyGreeting(%q) = %q, %q", tt.reply, name, banner)
		}
	}
}

func TestDetectHTTP(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "test/1.0")
	})
	plain := httptest.NewServer(handler)
	defer plain.Close()
	secure := httptest.NewTLSServer(handler)
	defer secure.Close()

	for want, server := range map[string]*httptest.Server{"http": plain, "https": secure} {
		port := server.Listener.Addr().(*net.TCPAddr).Port
		got, open := scanPort("127.0.0.1", port, time.Second)
		if !open || got.Service != want || !got.Detected || got.Banner != "test/1.0" {
			t.Errorf("got %+v, want a detected %s service", got, want)
		}
	}
}

func TestDetectSendsNothingToPrinters(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	received := make(chan int, 1)
	go func() {
		n, _ := server.Read(make([]byte, 10))
		received <- n
	}()

	detect(client, 9100, func() (net.Conn, error) {
		t.Error("opened a second connection to a printer port")
		return nil, net.ErrClosed
	})
	client.Close()
	if n := <-received; n != 0 {
		t.Errorf("sent %d bytes to a printer port", n)
	}
}
