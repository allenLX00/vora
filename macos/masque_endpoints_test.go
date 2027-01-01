package main

import (
	"net/netip"
	"testing"
)

func TestMasqueDefaultsBorrowedFromUsque(t *testing.T) {
	if masqueDefaultSNI != "speed.cloudflare.com" {
		t.Fatalf("masqueDefaultSNI = %q, want usque-app default speed.cloudflare.com", masqueDefaultSNI)
	}
	want := map[string]bool{
		"162.159.198.1": true,
		"162.159.198.2": true,
		"162.159.199.1": true,
		"162.159.199.2": true,
	}
	for _, p := range masquePoolsV4 {
		delete(want, p.Addr().String())
	}
	if len(want) != 0 {
		t.Fatalf("masquePoolsV4 missing H3 endpoints: %v", want)
	}
}

func TestMasqueH2CandidatesFixedAndExclusions(t *testing.T) {
	ips := masqueH2Candidates(false, 1, false)
	seen := map[netip.Addr]bool{}
	for _, a := range ips {
		if seen[a] {
			t.Fatalf("duplicate H2 candidate %s", a)
		}
		seen[a] = true
		if !a.Is4() || a.As4()[0] != 162 || a.As4()[1] != 159 {
			t.Fatalf("unexpected H2 candidate %s", a)
		}
		if a.As4()[3] == 1 {
			t.Fatalf("H2 candidates must exclude .1 (ordinary HTTPS cert): %s", a)
		}
	}
	if len(ips) < 2 || ips[0].String() != "162.159.198.2" || ips[1].String() != "162.159.199.2" {
		t.Fatalf("fixed .2 hosts must be first: %v", ips)
	}
	// Fixed 2 hosts + one sampled host per prefix.
	if len(ips) != 4 {
		t.Fatalf("sample=1 candidate count = %d, want 4 (%v)", len(ips), ips)
	}
}

func TestMasqueH2CandidatesFullIPv4(t *testing.T) {
	ips := masqueH2Candidates(false, 0, true)
	if len(ips) != 2+250*2 {
		t.Fatalf("full H2 IPv4 candidate count = %d, want 502", len(ips))
	}
	for _, a := range ips {
		o := a.As4()
		if o[0] != 162 || o[1] != 159 || (o[2] != 198 && o[2] != 199) {
			t.Fatalf("out-of-pool H2 candidate %s", a)
		}
		if o[3] == 1 || o[3] == 0 || o[3] >= 253 {
			t.Fatalf("unexpected H2 candidate %s", a)
		}
	}
}

func TestMasqueH2CandidatesIPv6Fixed(t *testing.T) {
	ips := masqueH2Candidates(true, 1, false)
	found := map[string]bool{}
	for _, a := range ips {
		found[a.String()] = true
	}
	if !found["2606:4700:103::2"] || !found["2606:4700:104::2"] {
		t.Fatalf("H2 IPv6 candidates missing fixed ::2 hosts: %v", ips)
	}
}
