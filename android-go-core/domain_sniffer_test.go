package voracore

import "testing"

func TestSniffHTTPHost(t *testing.T) {
	req := []byte("GET /generate_204 HTTP/1.1\r\nHost: www.google.com:80\r\nConnection: close\r\n\r\n")
	if got := sniffHTTPHost(req); got != "www.google.com" {
		t.Fatalf("expected www.google.com, got %q", got)
	}
}

func TestDomainCacheDNSResponse(t *testing.T) {
	// Minimal DNS response: QNAME=www.google.com -> A 142.250.196.100
	pkt := []byte{
		0x12, 0x34, 0x81, 0x80, // ID + flags
		0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, // QD=1, AN=1
		3, 'w', 'w', 'w', 6, 'g', 'o', 'o', 'g', 'l', 'e', 3, 'c', 'o', 'm', 0,
		0x00, 0x01, 0x00, 0x01, // QTYPE=A, QCLASS=IN
		0xC0, 0x0C, // Name pointer to offset 12
		0x00, 0x01, 0x00, 0x01, // TYPE=A, CLASS=IN
		0x00, 0x00, 0x00, 0x3C, // TTL=60
		0x00, 0x04, // RDLENGTH=4
		142, 250, 196, 100,
	}
	c := newDomainCache()
	c.recordDNSResponse(pkt)
	if got := c.lookup("142.250.196.100"); got != "www.google.com" {
		t.Fatalf("expected www.google.com, got %q", got)
	}
}
