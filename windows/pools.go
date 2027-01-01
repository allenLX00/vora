package main

import (
	"fmt"
	"math/rand"
	"net/netip"
	"strings"
)

var poolsV4 = []netip.Prefix{
	netip.MustParsePrefix("8.6.112.0/24"),
	netip.MustParsePrefix("8.34.70.0/24"),
	netip.MustParsePrefix("8.34.146.0/24"),
	netip.MustParsePrefix("8.35.211.0/24"),
	netip.MustParsePrefix("8.39.125.0/24"),
	netip.MustParsePrefix("8.39.204.0/24"),
	netip.MustParsePrefix("8.39.214.0/24"),
	netip.MustParsePrefix("8.47.69.0/24"),
	netip.MustParsePrefix("162.159.192.0/24"),
	netip.MustParsePrefix("162.159.195.0/24"),
	netip.MustParsePrefix("188.114.96.0/24"),
	netip.MustParsePrefix("188.114.97.0/24"),
	netip.MustParsePrefix("188.114.98.0/24"),
	netip.MustParsePrefix("188.114.99.0/24"),
}

var poolsV6 = []netip.Prefix{
	netip.MustParsePrefix("2606:4700:d0::/48"),
	netip.MustParsePrefix("2606:4700:d1::/48"),
}

var pools = poolsV4

// v6SampleCap bounds how many addresses one IPv6 prefix contributes to a scan.
const v6SampleCap = 64

func poolsFor(run protoRun, ipv6 bool) []netip.Prefix {
	if run.isMASQUE() {
		if ipv6 {
			if run.isH2() {
				return masqueH2PoolsV6
			}
			return masquePoolsV6
		}
		if run.isH2() {
			return masqueH2PoolsV4
		}
		return masquePoolsV4
	}
	if ipv6 {
		return poolsV6
	}
	return poolsV4
}

// Anything wider than /20 is what the built-in pools are for, and expandV4
// would enumerate the whole range.
const targetMinBitsV4 = 20

func parseTargets(spec string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, field := range strings.Split(spec, ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		p, err := parseTarget(field)
		if err != nil {
			return nil, err
		}
		if len(out) > 0 && out[0].Addr().Is4() != p.Addr().Is4() {
			return nil, fmt.Errorf("-target mixes IPv4 and IPv6: scan one family per run")
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("-target is empty")
	}
	return out, nil
}

func parseTarget(field string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(field); err == nil {
		return netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()), nil
	}
	p, err := netip.ParsePrefix(field)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("-target %q is neither an IP address nor a CIDR prefix", field)
	}
	if p.Addr().Is4() && p.Bits() < targetMinBitsV4 {
		return netip.Prefix{}, fmt.Errorf("-target %s is too wide: use /%d or narrower", field, targetMinBitsV4)
	}
	return p.Masked(), nil
}

func expandPools(perSubnet int) []netip.Addr {
	var ips []netip.Addr
	for _, p := range pools {
		if p.Addr().Is4() {
			ips = append(ips, expandV4(p, perSubnet)...)
			continue
		}
		ips = append(ips, expandV6(p, perSubnet)...)
	}
	return ips
}

// masqueH2Candidates builds the MASQUE H2 (TCP) address list. Borrowed from
// usque-app's automatic endpoint policy:
//   - the fixed .2 host of each block is always included first (the endpoint
//     the official client and converter use as the stable representative);
//   - .1 is never offered over H2: it serves an ordinary HTTPS certificate on
//     TCP rather than the enrolled MASQUE key;
//   - the remaining addresses are sampled from .3-.252 (for -sample) or cover
//     the whole .3-.252 range with -full, so the random per-/24 draw cannot
//     silently miss the working hosts as it did before.
func masqueH2Candidates(ipv6 bool, sample int, full bool) []netip.Addr {
	var out []netip.Addr
	seen := make(map[netip.Addr]bool, 16)
	add := func(a netip.Addr) {
		if !a.IsValid() {
			return
		}
		a = a.Unmap()
		if seen[a] {
			return
		}
		seen[a] = true
		out = append(out, a)
	}
	if ipv6 {
		for _, s := range []string{"2606:4700:103::2", "2606:4700:104::2"} {
			add(netip.MustParseAddr(s))
		}
		extras := sample
		if full {
			extras = v6SampleCap
		} else if extras <= 0 {
			extras = 5
		}
		for _, p := range masqueH2PoolsV6 {
			for _, a := range expandV6(p, extras) {
				add(a)
			}
		}
		return out
	}
	for _, s := range []string{"162.159.198.2", "162.159.199.2"} {
		add(netip.MustParseAddr(s))
	}
	const lo, hi = 3, 252 // .0/.1/.2/.253/.254/.255 are excluded from the random pool
	span := hi - lo + 1
	perPrefix := sample
	if full {
		perPrefix = span
	} else if perPrefix <= 0 {
		perPrefix = 5
	}
	if perPrefix > span {
		perPrefix = span
	}
	for _, third := range []byte{198, 199} {
		lasts := make([]int, span)
		for i := range lasts {
			lasts[i] = lo + i
		}
		rand.Shuffle(len(lasts), func(i, j int) { lasts[i], lasts[j] = lasts[j], lasts[i] })
		for _, last := range lasts[:perPrefix] {
			add(netip.AddrFrom4([4]byte{162, 159, third, byte(last)}))
		}
	}
	return out
}

func expandV4(p netip.Prefix, perSubnet int) []netip.Addr {
	p = p.Masked()
	var ips []netip.Addr
	for a := p.Addr(); p.Contains(a); a = a.Next() {
		ips = append(ips, a)
	}
	if perSubnet <= 0 || perSubnet >= len(ips) {
		return ips
	}
	rand.Shuffle(len(ips), func(i, j int) { ips[i], ips[j] = ips[j], ips[i] })
	return ips[:perSubnet]
}

func expandV6(p netip.Prefix, perSubnet int) []netip.Addr {
	count := perSubnet
	// A /48 of Cloudflare anycast is one routing domain: every address inside it
	// lands on the same edge fleet, so sampling it as densely as IPv4 buys
	// nothing and costs the scan minutes. 64 per prefix (128 across the two
	// built-in pools) is plenty to find a working endpoint; an explicit -n still
	// wins, and an explicit -target is scanned verbatim.
	if count <= 0 || count >= v6SampleCap {
		count = v6SampleCap
	}
	base := p.Masked().Addr().As16()
	// Random bytes below the prefix, mirroring upstream endpoint6(): hextet 4
	// stays 0 for the /48 pools.
	start := max(8, (p.Bits()+7)/8)
	if start == 16 {
		return []netip.Addr{p.Addr()}
	}
	ips := make([]netip.Addr, 0, count)
	for i := 0; i < count; i++ {
		a := base
		for b := start; b < 16; b++ {
			a[b] = byte(rand.Intn(256))
		}
		ips = append(ips, netip.AddrFrom16(a))
	}
	return ips
}
