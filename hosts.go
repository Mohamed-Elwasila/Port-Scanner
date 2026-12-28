package main

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

const maxHosts = 65536

type target struct {
	name    string
	address string
}

func parseHosts(spec string) ([]target, error) {
	var targets []target
	seen := make(map[string]bool)
	add := func(name, address string) error {
		if seen[address] {
			return nil
		}
		if len(targets) == maxHosts {
			return fmt.Errorf("too many hosts: the limit is %d", maxHosts)
		}
		seen[address] = true
		targets = append(targets, target{name: name, address: address})
		return nil
	}

	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("invalid hosts %q: use a list such as localhost,192.168.1.0/24", spec)
		}

		if !strings.Contains(part, "/") {
			addresses, err := net.LookupHost(part)
			if err != nil {
				return nil, fmt.Errorf("cannot find host %q", part)
			}
			if err := add(part, preferIPv4(addresses)); err != nil {
				return nil, err
			}
			continue
		}

		network, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("invalid network %q: use a range such as 192.168.1.0/24", part)
		}
		network = network.Masked()
		for ip := network.Addr(); network.Contains(ip); ip = ip.Next() {
			if isReserved(network, ip) {
				continue
			}
			if err := add(ip.String(), ip.String()); err != nil {
				return nil, err
			}
		}
	}
	return targets, nil
}

// network and broadcast addresses
func isReserved(network netip.Prefix, ip netip.Addr) bool {
	if !ip.Is4() || network.Bits() >= 31 {
		return false
	}
	return ip == network.Addr() || !network.Contains(ip.Next())
}

// localhost can resolve to ::1 first
func preferIPv4(addresses []string) string {
	for _, address := range addresses {
		if ip := net.ParseIP(address); ip != nil && ip.To4() != nil {
			return address
		}
	}
	return addresses[0]
}
