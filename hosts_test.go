package main

import (
	"testing"
)

func TestParseHosts(t *testing.T) {
	tests := []struct {
		spec        string
		count       int
		first, last string
	}{
		{"127.0.0.1", 1, "127.0.0.1", "127.0.0.1"},
		{"192.168.1.0/24", 254, "192.168.1.1", "192.168.1.254"},
		{"192.168.1.77/24", 254, "192.168.1.1", "192.168.1.254"},
		{"10.0.0.0/30", 2, "10.0.0.1", "10.0.0.2"},
		{"10.0.0.0/31", 2, "10.0.0.0", "10.0.0.1"},
		{"10.0.0.5/32", 1, "10.0.0.5", "10.0.0.5"},
		{"255.255.255.252/30", 2, "255.255.255.253", "255.255.255.254"},
		{"10.0.0.1, 10.0.0.0/30", 2, "10.0.0.1", "10.0.0.2"},
		{"10.0.0.0/16", 65534, "10.0.0.1", "10.0.255.254"},
		{"fd00::/126", 4, "fd00::", "fd00::3"},
	}
	for _, tt := range tests {
		got, err := parseHosts(tt.spec)
		if err != nil {
			t.Errorf("parseHosts(%q): %v", tt.spec, err)
			continue
		}
		if len(got) != tt.count || got[0].address != tt.first || got[len(got)-1].address != tt.last {
			t.Errorf("parseHosts(%q) = %d hosts, %s to %s", tt.spec, len(got), got[0].address, got[len(got)-1].address)
		}
	}
}

func TestParseHostsRejectsBadInput(t *testing.T) {
	for _, spec := range []string{"", "127.0.0.1,", "10.0.0.0/33", "10.0.0/24", "localhost/24", "10.0.0.0/8", "fd00::/64", "no-such-host.invalid"} {
		if got, err := parseHosts(spec); err == nil {
			t.Errorf("parseHosts(%q) = %d hosts, want an error", spec, len(got))
		}
	}
}

func TestPreferIPv4(t *testing.T) {
	if got := preferIPv4([]string{"::1", "127.0.0.1"}); got != "127.0.0.1" {
		t.Errorf("got %q, want the IPv4 address", got)
	}
	if got := preferIPv4([]string{"::1"}); got != "::1" {
		t.Errorf("got %q, want the only address", got)
	}
}
