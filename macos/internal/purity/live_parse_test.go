package purity

import (
	"testing"
)

// The IPPure /v1/info response observed live (2026-12-05, this VM's IPv6
// egress): geo fields with a NUMERIC asn and asOrganization, no fraud fields.
// A parser must keep the record and report the missing fraud fields as a
// gate failure — never fail the whole parse because of the asn shape.
const geoOnlyBody = `{"ip":"2606:54c1:1:516::3ff:74","asn":13335,"asOrganization":"Cloudflare, Inc.","country":"United States","countryCode":"US"}`

func TestIPPureASNNumberAndOrg(t *testing.T) {
	l, d := ParseIPPureDiag([]byte(`{"ip":"192.0.2.1","fraudScore":44,"isResidential":false,"isBroadcast":true,"asn":14061,"asOrganization":"DigitalOcean, LLC"}`), sampleIP)
	if l == nil {
		t.Fatalf("parse failed, diag %v", d)
	}
	if l.ASN == nil || *l.ASN != 14061 {
		t.Fatalf("ASN = %v, want 14061", l.ASN)
	}
	if l.ASNOrg != "DigitalOcean, LLC" {
		t.Fatalf("ASNOrg = %q", l.ASNOrg)
	}
	if l.Score == nil || *l.Score != 44 || l.Residential == nil || *l.Residential || l.Broadcast == nil || !*l.Broadcast {
		t.Fatalf("fraud fields lost: %+v", l)
	}
}

func TestIPPureASNStringForm(t *testing.T) {
	l, _ := ParseIPPureDiag([]byte(`{"ip":"192.0.2.1","fraudScore":7,"isResidential":true,"isBroadcast":false,"asn":"AS14061"}`), sampleIP)
	if l == nil || l.ASN == nil || *l.ASN != 14061 {
		t.Fatalf("string ASN not parsed: %+v", l)
	}
}

func TestIPPureGeoOnlyResponseStillParses(t *testing.T) {
	l, d := ParseIPPureDiag([]byte(geoOnlyBody), "2606:54c1:1:516::3ff:74")
	if l != nil {
		t.Fatalf("IPv6 response must not parse as an IPv4 live result: %+v", l)
	}
	if d != DiagIPMismatch && d != DiagNotIPv4 {
		t.Fatalf("diag = %v, want an IP-shape diagnosis", d)
	}
	// Same body shape, IPv4 address, no fraud fields: parses, but the fraud
	// fields stay missing so the gate (not the parser) rejects it.
	l, d = ParseIPPureDiag([]byte(`{"ip":"192.0.2.1","asn":13335,"asOrganization":"Cloudflare, Inc."}`), sampleIP)
	if l == nil {
		t.Fatalf("geo-only IPv4 response must parse, diag %v", d)
	}
	if l.Score != nil || l.Residential != nil || l.Broadcast != nil {
		t.Fatalf("absent fraud fields became values: %+v", l)
	}
	if l.ASN == nil || *l.ASN != 13335 || l.ASNOrg != "Cloudflare, Inc." {
		t.Fatalf("ASN fields lost: %+v", l)
	}
}

func TestIPPureMalformedASNIsNotFatal(t *testing.T) {
	l, _ := ParseIPPureDiag([]byte(`{"ip":"192.0.2.1","fraudScore":7,"isResidential":true,"isBroadcast":false,"asn":{"x":1}}`), sampleIP)
	if l == nil {
		t.Fatal("malformed asn killed the parse")
	}
	if l.ASN != nil {
		t.Fatalf("malformed asn became %v", *l.ASN)
	}
	if l.Score == nil || *l.Score != 7 {
		t.Fatalf("fraud score lost: %+v", l)
	}
}

func TestIPPureDiagKinds(t *testing.T) {
	if _, d := ParseIPPureDiag([]byte(`not json`), sampleIP); d != DiagJSON {
		t.Fatalf("diag = %v, want json", d)
	}
	if _, d := ParseIPPureDiag([]byte(`{"ip":"192.0.2.2","fraudScore":7}`), sampleIP); d != DiagIPMismatch {
		t.Fatalf("diag = %v, want ip_mismatch", d)
	}
	if _, d := ParseIPPureDiag([]byte(`{"ip":"192.0.2.1"}`), sampleIP); d != DiagScoreMissing {
		t.Fatalf("diag = %v, want score_missing", d)
	}
	if l, d := ParseIPPureDiag([]byte(`{"ip":"192.0.2.1","fraudScore":7,"isResidential":true,"isBroadcast":false}`), sampleIP); l == nil || d != DiagOK {
		t.Fatalf("clean parse diag = %v, live = %+v", d, l)
	}
	if _, d := ParseIPPureDiag([]byte(`{"ip":"192.0.2.1","fraudScore":101}`), sampleIP); d != DiagScoreMissing {
		t.Fatalf("out-of-range score diag = %v, want score_missing", d)
	}
}
