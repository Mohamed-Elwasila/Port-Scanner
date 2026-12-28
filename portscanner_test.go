package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"reflect"
	"strconv"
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

	got, open := scanPort("127.0.0.1", port, time.Second)
	if !open {
		t.Fatalf("expected port %d to be open", port)
	}
	if got.Banner != "SSH-2.0-TestServer" || got.Service != "ssh" || !got.Detected {
		t.Errorf("got %+v, want a detected ssh service", got)
	}
}

func TestScanPortOpenSilent(t *testing.T) {
	port := startListener(t, func(c net.Conn) {
		time.Sleep(4 * bannerTimeout)
	})

	got, open := scanPort("127.0.0.1", port, time.Second)
	if !open {
		t.Fatalf("expected port %d to be open", port)
	}
	if got.Banner != "" || got.Detected {
		t.Errorf("got %+v, want nothing detected", got)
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

	if _, open := scanPort("127.0.0.1", port, time.Second); open {
		t.Errorf("expected port %d to be closed", port)
	}
}

func TestCleanBannerKeepsCharactersWhole(t *testing.T) {
	got := cleanBanner([]byte("a" + strings.Repeat("é", 60)))
	if strings.ContainsRune(got, '\uFFFD') || !strings.HasSuffix(got, "é...") {
		t.Errorf("banner was cut in the middle of a character: %q", got)
	}
}

func TestParsePorts(t *testing.T) {
	tests := []struct {
		spec string
		want []int
	}{
		{"80", []int{80}},
		{"443, 22,80", []int{22, 80, 443}},
		{"20-23", []int{20, 21, 22, 23}},
		{"22,20-23,22", []int{20, 21, 22, 23}},
		{"65535", []int{65535}},
	}
	for _, tt := range tests {
		got, err := parsePorts(tt.spec)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parsePorts(%q) = %v, %v, want %v", tt.spec, got, err, tt.want)
		}
	}
}

func TestParsePortsRejectsBadInput(t *testing.T) {
	for _, spec := range []string{"", "abc", "0", "65536", "-1", "80-", "100-50", "80,,443", "1-99999"} {
		if ports, err := parsePorts(spec); err == nil {
			t.Errorf("parsePorts(%q) = %v, want an error", spec, ports)
		}
	}
}

func TestRunRejectsBadArguments(t *testing.T) {
	tests := [][]string{
		{"-ports", "80"},
		{"-host", "127.0.0.1", "-ports", "abc"},
		{"-host", "127.0.0.1", "-workers", "0"},
		{"-host", "127.0.0.1", "-timeout", "0s"},
		{"-host", "127.0.0.1", "-rate", "-1"},
		{"-host", "127.0.0.1", "extra"},
		{"-nonsense"},
	}
	for _, args := range tests {
		var out, errOut bytes.Buffer
		if code := run(args, strings.NewReader(""), &out, &errOut); code != 2 {
			t.Errorf("run(%v) = %d, want 2", args, code)
		}
		if out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("run(%v): the error belongs on the error stream", args)
		}
	}
}

func TestRunReportsUnknownHost(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"-host", "no-such-host.invalid"}, strings.NewReader(""), &out, &errOut); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}

func TestRunPrintsOnlyJSON(t *testing.T) {
	port := startListener(t, func(c net.Conn) { c.Write([]byte("SSH-2.0-TestServer\r\n")) })

	var out, errOut bytes.Buffer
	args := []string{"-host", "127.0.0.1", "-ports", strconv.Itoa(port), "-json"}
	if code := run(args, strings.NewReader(""), &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d: %s", code, errOut.String())
	}
	var got report
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	want := []hostReport{{Host: "127.0.0.1", Address: "127.0.0.1", Open: []scanResult{
		{Port: port, Service: "ssh", Detected: true, Banner: "SSH-2.0-TestServer"},
	}}}
	if got.HostsScanned != 1 || got.PortsPerHost != 1 || !reflect.DeepEqual(got.Hosts, want) {
		t.Errorf("got %+v, want hosts %+v", got, want)
	}
}

func TestRunAsksWhenThereAreNoArguments(t *testing.T) {
	port := startListener(t, func(net.Conn) {})

	var out, errOut bytes.Buffer
	answers := strings.NewReader("127.0.0.1\n" + strconv.Itoa(port) + "\n")
	if code := run(nil, answers, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "127.0.0.1: 1 open port(s)") {
		t.Errorf("unexpected output:\n%s", out.String())
	}
}

func TestScanFindsPortsOnSeveralHosts(t *testing.T) {
	port := startListener(t, func(c net.Conn) { c.Write([]byte("SSH-2.0-TestServer\r\n")) })

	targets := []target{{"127.0.0.2", "127.0.0.2"}, {"local", "127.0.0.1"}}
	hosts := scan(config{targets: targets, ports: []int{port}, timeout: time.Second, workers: 4}, io.Discard)
	if len(hosts) != 1 || hosts[0].Host != "local" || len(hosts[0].Open) != 1 {
		t.Errorf("got %+v, want one open port on local", hosts)
	}
}

func TestRateLimit(t *testing.T) {
	jobs := make(chan job)
	cfg := config{targets: []target{{"a", "a"}, {"b", "b"}}, ports: []int{1, 2, 3, 4, 5}, rate: 50}
	start := time.Now()
	go sendJobs(cfg, jobs)
	count := 0
	for range jobs {
		count++
	}
	// nine gaps of 20ms
	if took := time.Since(start); count != 10 || took < 180*time.Millisecond || took > time.Second {
		t.Errorf("sent %d jobs in %v, want 10 in about 180ms", count, took)
	}
}
