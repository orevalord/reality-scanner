package main

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"strings"
	"time"
)

type dnsToolKind int

const (
	dnsToolGo dnsToolKind = iota
	dnsToolDig
	dnsToolNslookup
)

// resolveTool picks the DNS command-line tool. "auto" prefers dig, then
// nslookup, and falls back to the Go resolver when neither binary is present.
func resolveTool(name string) (dnsToolKind, string) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "go":
		return dnsToolGo, ""
	case "dig":
		if path, err := exec.LookPath("dig"); err == nil {
			return dnsToolDig, path
		}
		return dnsToolGo, ""
	case "nslookup":
		if path, err := exec.LookPath("nslookup"); err == nil {
			return dnsToolNslookup, path
		}
		return dnsToolGo, ""
	default: // auto
		if path, err := exec.LookPath("dig"); err == nil {
			return dnsToolDig, path
		}
		if path, err := exec.LookPath("nslookup"); err == nil {
			return dnsToolNslookup, path
		}
		return dnsToolGo, ""
	}
}

// dnsRecords resolves the domain through dig/nslookup (or the Go resolver as
// a fallback) and returns the relation between the resolved A records and the
// scanned IP plus the IPv6 flag.
//
// A REALITY server presents the certificate of a real website it masks as.
// The domain of that website resolves to the original website IP, which is
// different from the scanned IP, so the result is FOREIGN_REALITY (or
// SUBNET_PROXY when the original IP is in the same /24).
func dnsRecords(ctx context.Context, domain string, ip net.IP, timeout time.Duration, toolName string) (string, bool) {
	target := ip.To4()
	if target == nil {
		return DNSMismatch, false
	}

	kind, binary := resolveTool(toolName)
	var aRecords, aaaaRecords []net.IP
	if kind != dnsToolGo {
		var ok bool
		aRecords, aaaaRecords, ok = lookupWithTool(ctx, kind, binary, domain, timeout)
		if !ok {
			aRecords = nil
			aaaaRecords = nil
		} else {
			return classifyDNS(aRecords, aaaaRecords, target)
		}
	}

	aRecords = lookupWithGo(ctx, domain, "ip4", timeout)
	aaaaRecords = lookupWithGo(ctx, domain, "ip6", timeout)
	return classifyDNS(aRecords, aaaaRecords, target)
}

func classifyDNS(aRecords, aaaaRecords []net.IP, target net.IP) (string, bool) {
	target = target.To4()
	if target == nil {
		return DNSMismatch, false
	}
	hasIPv6 := len(aaaaRecords) > 0
	if len(aRecords) == 0 {
		return DNSMismatch, hasIPv6
	}

	subnet := false
	for _, candidate := range aRecords {
		ip4 := candidate.To4()
		if ip4 == nil {
			continue
		}
		if ip4.Equal(target) {
			return DNSExact, hasIPv6
		}
		if ip4[0] == target[0] && ip4[1] == target[1] && ip4[2] == target[2] {
			subnet = true
		}
	}
	if subnet {
		return DNSSubnet, hasIPv6
	}
	return DNSMismatch, hasIPv6
}

func lookupWithTool(ctx context.Context, kind dnsToolKind, binary, domain string, timeout time.Duration) ([]net.IP, []net.IP, bool) {
	aCtx, cancel := context.WithTimeout(ctx, timeout)
	aRecords, errA := runLookupTool(aCtx, kind, binary, domain, "A")
	cancel()

	aaaaCtx, cancel := context.WithTimeout(ctx, timeout)
	aaaaRecords, errAAAA := runLookupTool(aaaaCtx, kind, binary, domain, "AAAA")
	cancel()

	if errA != nil && errAAAA != nil {
		return nil, nil, false
	}
	return aRecords, aaaaRecords, true
}

func runLookupTool(ctx context.Context, kind dnsToolKind, binary, domain, qtype string) ([]net.IP, error) {
	var args []string
	switch kind {
	case dnsToolDig:
		args = []string{"+short", "+tries=1", qtype, domain}
	case dnsToolNslookup:
		args = []string{"-type=" + qtype, domain}
	default:
		return nil, errors.New("unsupported DNS tool")
	}

	cmd := exec.CommandContext(ctx, binary, args...)
	out, err := cmd.Output()

	var ips []net.IP
	if len(out) > 0 {
		if kind == dnsToolDig {
			ips = parseDigOutput(string(out), qtype)
		} else {
			ips = parseNslookupOutput(string(out), qtype)
		}
	}
	if err != nil && len(ips) == 0 {
		return nil, err
	}
	return ips, nil
}

func lookupWithGo(ctx context.Context, domain, network string, timeout time.Duration) []net.IP {
	lctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	records, _ := net.DefaultResolver.LookupIP(lctx, network, domain)
	return records
}

func parseDigOutput(output, qtype string) []net.IP {
	return parseIPLines(output, qtype)
}

// parseNslookupOutput skips the leading server block (Server/Address or their
// localized variants) and extracts answer IPs from the remaining lines.
func parseNslookupOutput(output, qtype string) []net.IP {
	text := strings.ReplaceAll(output, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for i := start; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			hasContentAfter := false
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) != "" {
					hasContentAfter = true
					break
				}
			}
			if hasContentAfter {
				start = i + 1
			}
			break
		}
	}
	return parseIPLines(strings.Join(lines[start:], "\n"), qtype)
}

func parseIPLines(text, qtype string) []net.IP {
	seen := make(map[string]bool)
	var out []net.IP

	for _, line := range strings.Split(text, "\n") {
		for _, field := range strings.Fields(line) {
			candidate := strings.Trim(field, "(),;[]\"'")
			ip := net.ParseIP(candidate)
			if ip == nil {
				continue
			}
			if qtype == "A" {
				ip4 := ip.To4()
				if ip4 == nil {
					continue
				}
				key := ip4.String()
				if seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, ip4)
				continue
			}
			if ip.To4() != nil {
				continue
			}
			key := ip.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, ip)
		}
	}
	return out
}
