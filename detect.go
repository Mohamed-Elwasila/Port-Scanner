package main

import (
	"bytes"
	"crypto/tls"
	"net"
	"strings"
	"time"
)

const bannerTimeout = 1 * time.Second

func detect(conn net.Conn, port int, dial func() (net.Conn, error)) (name, bannerText string) {
	if reply := read(conn); len(reply) > 0 {
		return identifyGreeting(reply)
	}

	// printers would print it
	if port >= 9100 && port <= 9107 {
		return "", ""
	}

	// only checking for TLS
	secure := tls.Client(conn, &tls.Config{InsecureSkipVerify: true})
	conn.SetDeadline(time.Now().Add(bannerTimeout))
	if secure.Handshake() == nil {
		if name, bannerText := identifyReply(askHTTP(secure)); name == "http" {
			return "https", bannerText
		}
		return "tls", ""
	}

	plain, err := dial()
	if err != nil {
		return "", ""
	}
	defer plain.Close()
	return identifyReply(askHTTP(plain))
}

func read(conn net.Conn) []byte {
	conn.SetReadDeadline(time.Now().Add(bannerTimeout))
	buf := make([]byte, 1024)
	n, _ := conn.Read(buf)
	return buf[:n]
}

// Redis rejects a Host header
func askHTTP(conn net.Conn) []byte {
	conn.SetDeadline(time.Now().Add(bannerTimeout))
	if _, err := conn.Write([]byte("GET / HTTP/1.0\r\n\r\n")); err != nil {
		return nil
	}
	return read(conn)
}

func identifyGreeting(reply []byte) (name, bannerText string) {
	// MySQL and MariaDB
	if len(reply) > 5 && reply[3] == 0 && reply[4] == 10 {
		if version, _, found := bytes.Cut(reply[5:], []byte{0}); found {
			if bytes.Contains(version, []byte("MariaDB")) {
				return "mariadb", cleanBanner(version)
			}
			return "mysql", cleanBanner(version)
		}
	}

	text := string(reply)
	upper := strings.ToUpper(text)
	bannerText = cleanBanner(reply)
	switch {
	case strings.HasPrefix(text, "SSH-"):
		return "ssh", bannerText
	case strings.HasPrefix(text, "RFB "):
		return "vnc", bannerText
	case strings.HasPrefix(text, "+OK"):
		return "pop3", bannerText
	case strings.HasPrefix(text, "* OK"):
		return "imap", bannerText
	case strings.HasPrefix(text, "220") && strings.Contains(upper, "SMTP"):
		return "smtp", bannerText
	case strings.HasPrefix(text, "220") && strings.Contains(upper, "FTP"):
		return "ftp", bannerText
	}
	return "", bannerText
}

func identifyReply(reply []byte) (name, bannerText string) {
	text := string(reply)
	switch {
	case strings.HasPrefix(text, "HTTP/"):
		for _, line := range strings.Split(text, "\r\n") {
			key, value, _ := strings.Cut(line, ":")
			if strings.EqualFold(key, "Server") {
				return "http", cleanBanner([]byte(strings.TrimSpace(value)))
			}
		}
		return "http", ""
	case strings.HasPrefix(text, "-ERR wrong number of arguments for 'get'"),
		strings.HasPrefix(text, "-NOAUTH"), strings.HasPrefix(text, "-DENIED Redis"):
		return "redis", ""
	}
	return "", cleanBanner(reply)
}
