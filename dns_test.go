package main

import (
	"net"
	"testing"
)

func TestParseDigOutput(t *testing.T) {
	aOutput := `example.com.
93.184.216.34
93.184.216.34
`
	gotA := parseDigOutput(aOutput, "A")
	if len(gotA) != 1 || gotA[0].String() != "93.184.216.34" {
		t.Fatalf("parseDigOutput(A) = %v", gotA)
	}

	aaaaOutput := `2606:2800:220:1:248:1893:25c8:1946
93.184.216.34
`
	gotAAAA := parseDigOutput(aaaaOutput, "AAAA")
	if len(gotAAAA) != 1 || gotAAAA[0].String() != "2606:2800:220:1:248:1893:25c8:1946" {
		t.Fatalf("parseDigOutput(AAAA) = %v", gotAAAA)
	}

	if got := parseDigOutput("", "A"); len(got) != 0 {
		t.Fatalf("parseDigOutput(empty) = %v", got)
	}
}

func TestParseNslookupOutput(t *testing.T) {
	tests := []struct {
		name   string
		output string
		qtype  string
		want   []string
	}{
		{
			name: "windows localized header and multiple addresses",
			output: "Сервер:  UnKnown\r\n" +
				"Address:  192.168.1.1\r\n" +
				"\r\n" +
				"Имя:     example.com\r\n" +
				"Addresses:  8.6.112.0\r\n" +
				"\t  8.47.69.0\r\n",
			qtype: "A",
			want:  []string{"8.6.112.0", "8.47.69.0"},
		},
		{
			name: "windows ipv6",
			output: "\r\n" +
				"Server:  UnKnown\r\n" +
				"Address:  192.168.1.1\r\n" +
				"\r\n" +
				"Non-authoritative answer:\r\n" +
				"Name:    example.com\r\n" +
				"Addresses:  2a06:98c1:3122:8000::\r\n" +
				"\t  2a06:98c1:3123:8000::\r\n",
			qtype: "AAAA",
			want:  []string{"2a06:98c1:3122:8000::", "2a06:98c1:3123:8000::"},
		},
		{
			name: "linux header",
			output: "Server:\t\t127.0.0.53\n" +
				"Address:\t127.0.0.53#53\n" +
				"\n" +
				"Non-authoritative answer:\n" +
				"Name:\texample.com\n" +
				"Address: 93.184.216.34\n",
			qtype: "A",
			want:  []string{"93.184.216.34"},
		},
		{
			name: "nxdomain only server block",
			output: "Server:  UnKnown\r\n" +
				"Address:  192.168.1.1\r\n" +
				"\r\n" +
				"*** UnKnown can't find nonexistent.example: Non-existent domain\r\n",
			qtype: "A",
			want:  nil,
		},
		{
			name:   "direct answer without header",
			output: "Name: example.com\nAddress: 93.184.216.34\n",
			qtype:  "A",
			want:   []string{"93.184.216.34"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := parseNslookupOutput(test.output, test.qtype)
			if len(got) != len(test.want) {
				t.Fatalf("parseNslookupOutput() = %v, want %v", got, test.want)
			}
			for i := range got {
				if got[i].String() != test.want[i] {
					t.Fatalf("parseNslookupOutput()[%d] = %s, want %s", i, got[i], test.want[i])
				}
			}
		})
	}
}

func TestClassifyDNS(t *testing.T) {
	ip := func(s string) net.IP {
		return net.ParseIP(s)
	}
	ips := func(values ...string) []net.IP {
		out := make([]net.IP, 0, len(values))
		for _, v := range values {
			out = append(out, ip(v))
		}
		return out
	}

	tests := []struct {
		name      string
		target    string
		aRecords  []net.IP
		aaaa      []net.IP
		want      string
		wantHasV6 bool
	}{
		{
			name:      "exact match",
			target:    "89.110.94.83",
			aRecords:  ips("89.110.94.83", "89.110.94.84"),
			aaaa:      ips("2a06:98c1:3122:8000::"),
			want:      DNSExact,
			wantHasV6: true,
		},
		{
			name:     "same subnet other ip is subnet proxy",
			target:   "89.110.94.83",
			aRecords: ips("89.110.94.84"),
			want:     DNSSubnet,
		},
		{
			name:      "different ip is reality mismatch",
			target:    "89.110.94.83",
			aRecords:  ips("8.6.112.0"),
			aaaa:      ips("2a06:98c1:3122:8000::"),
			want:      DNSMismatch,
			wantHasV6: true,
		},
		{
			name:      "no a records is mismatch",
			target:    "89.110.94.83",
			aaaa:      ips("2a06:98c1:3122:8000::"),
			want:      DNSMismatch,
			wantHasV6: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, hasV6 := classifyDNS(test.aRecords, test.aaaa, ip(test.target))
			if got != test.want || hasV6 != test.wantHasV6 {
				t.Fatalf("classifyDNS() = (%s, %v), want (%s, %v)",
					got, hasV6, test.want, test.wantHasV6)
			}
		})
	}
}

func TestResolveToolExplicitGo(t *testing.T) {
	kind, binary := resolveTool("go")
	if kind != dnsToolGo || binary != "" {
		t.Fatalf("resolveTool(go) = (%v, %q), want Go resolver", kind, binary)
	}
}
