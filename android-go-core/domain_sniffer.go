package voracore

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"time"
)

type domainEntry struct {
	domain    string
	expiresAt time.Time
}

// domainCache maps resolved IP addresses back to their queried domain names
// (from DNS responses) so Android tun0 raw-IP connections can send domain names
// in HTTP CONNECT requests to residential HTTP proxies that forbid raw-IP CONNECT.
type domainCache struct {
	mu      sync.RWMutex
	entries map[string]domainEntry
}

func newDomainCache() *domainCache {
	return &domainCache{
		entries: make(map[string]domainEntry, 256),
	}
}

func (c *domainCache) put(ip, domain string) {
	if c == nil || ip == "" || domain == "" {
		return
	}
	domain = strings.TrimSuffix(strings.TrimSpace(domain), ".")
	if domain == "" || net.ParseIP(domain) != nil {
		return
	}
	c.mu.Lock()
	if len(c.entries) > 4096 {
		now := time.Now()
		for k, v := range c.entries {
			if now.After(v.expiresAt) {
				delete(c.entries, k)
			}
		}
	}
	c.entries[ip] = domainEntry{
		domain:    domain,
		expiresAt: time.Now().Add(15 * time.Minute),
	}
	c.mu.Unlock()
}

func (c *domainCache) lookup(ip string) string {
	if c == nil || ip == "" {
		return ""
	}
	c.mu.RLock()
	e, ok := c.entries[ip]
	c.mu.RUnlock()
	if !ok || time.Now().After(e.expiresAt) {
		return ""
	}
	return e.domain
}

// recordDNSResponse parses a raw RFC1035 DNS response packet and maps all
// returned A (IPv4) and AAAA (IPv6) record IPs back to the queried QNAME.
func (c *domainCache) recordDNSResponse(pkt []byte) {
	if c == nil || len(pkt) < 12 {
		return
	}
	qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
	anCount := int(binary.BigEndian.Uint16(pkt[6:8]))
	if qdCount == 0 || anCount == 0 {
		return
	}

	off := 12
	qname, nextOff, ok := readDNSName(pkt, off, 0)
	if !ok || nextOff+4 > len(pkt) {
		return
	}
	off = nextOff + 4 // skip QTYPE + QCLASS

	// Skip any extra questions
	for i := 1; i < qdCount; i++ {
		_, next, valid := readDNSName(pkt, off, 0)
		if !valid || next+4 > len(pkt) {
			return
		}
		off = next + 4
	}

	for i := 0; i < anCount; i++ {
		_, next, valid := readDNSName(pkt, off, 0)
		if !valid || next+10 > len(pkt) {
			return
		}
		rtype := binary.BigEndian.Uint16(pkt[next : next+2])
		rdLen := int(binary.BigEndian.Uint16(pkt[next+8 : next+10]))
		rdataStart := next + 10
		if rdataStart+rdLen > len(pkt) {
			return
		}
		if rtype == 1 && rdLen == 4 { // A
			ip := net.IP(pkt[rdataStart : rdataStart+4]).String()
			c.put(ip, qname)
		} else if rtype == 28 && rdLen == 16 { // AAAA
			ip := net.IP(pkt[rdataStart : rdataStart+16]).String()
			c.put(ip, qname)
		}
		off = rdataStart + rdLen
	}
}

func readDNSName(pkt []byte, off int, depth int) (string, int, bool) {
	if depth > 10 {
		return "", 0, false
	}
	var labels []string
	jumped := false
	origNext := off
	for {
		if off >= len(pkt) {
			return "", 0, false
		}
		l := int(pkt[off])
		if l == 0 {
			if !jumped {
				origNext = off + 1
			}
			break
		}
		if l&0xC0 == 0xC0 {
			if off+1 >= len(pkt) {
				return "", 0, false
			}
			ptr := int(binary.BigEndian.Uint16(pkt[off:off+2]) & 0x3FFF)
			if !jumped {
				origNext = off + 2
				jumped = true
			}
			sub, _, ok := readDNSName(pkt, ptr, depth+1)
			if !ok {
				return "", 0, false
			}
			if sub != "" {
				labels = append(labels, sub)
			}
			break
		}
		off++
		if off+l > len(pkt) {
			return "", 0, false
		}
		labels = append(labels, string(pkt[off:off+l]))
		off += l
	}
	return strings.Join(labels, "."), origNext, true
}

// sniffTLSSNI extracts the Server Name Indication (SNI) hostname from a TLS
// ClientHello record without consuming any cryptographic state.
func sniffTLSSNI(data []byte) string {
	// TLS record header: 5 bytes (type=0x16 handshake, version, length)
	if len(data) < 43 || data[0] != 0x16 {
		return ""
	}
	// Handshake header: type=0x01 ClientHello, 3-byte length
	if data[5] != 0x01 {
		return ""
	}
	// Skip record header (5) + handshake header (4) + client version (2) + random (32) = 43
	pos := 43
	if pos >= len(data) {
		return ""
	}
	// Session ID
	sessLen := int(data[pos])
	pos += 1 + sessLen
	if pos+2 > len(data) {
		return ""
	}
	// Cipher Suites
	csLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
	pos += 2 + csLen
	if pos+1 > len(data) {
		return ""
	}
	// Compression Methods
	compLen := int(data[pos])
	pos += 1 + compLen
	if pos+2 > len(data) {
		return ""
	}
	// Extensions
	extTotal := int(binary.BigEndian.Uint16(data[pos : pos+2]))
	pos += 2
	end := pos + extTotal
	if end > len(data) {
		end = len(data)
	}
	for pos+4 <= end {
		extType := binary.BigEndian.Uint16(data[pos : pos+2])
		extLen := int(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
		pos += 4
		if pos+extLen > end {
			break
		}
		if extType == 0x0000 && extLen >= 5 { // server_name
			listLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
			p := pos + 2
			listEnd := p + listLen
			if listEnd > pos+extLen {
				listEnd = pos + extLen
			}
			for p+3 <= listEnd {
				nameType := data[p]
				nameLen := int(binary.BigEndian.Uint16(data[p+1 : p+3]))
				p += 3
				if p+nameLen > listEnd {
					break
				}
				if nameType == 0x00 && nameLen > 0 {
					host := string(data[p : p+nameLen])
					if net.ParseIP(host) == nil {
						return host
					}
				}
				p += nameLen
			}
		}
		pos += extLen
	}
	return ""
}

// sniffHTTPHost extracts the Host header from a plain HTTP/1.x request.
func sniffHTTPHost(data []byte) string {
	idx := bytes.Index(data, []byte("\r\n\r\n"))
	head := data
	if idx > 0 {
		head = data[:idx]
	}
	lines := bytes.Split(head, []byte("\r\n"))
	for i := 1; i < len(lines); i++ {
		line := string(lines[i])
		if len(line) > 5 && strings.EqualFold(line[:5], "host:") {
			val := strings.TrimSpace(line[5:])
			if h, _, err := net.SplitHostPort(val); err == nil {
				val = h
			}
			if val != "" && net.ParseIP(val) == nil {
				return val
			}
		}
	}
	return ""
}
