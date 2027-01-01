//go:build !windows && !darwin

package core

const (
	TunDNSv4 = "198.18.0.2"
	TunDNSv6 = "fdfe:dcba:9876::2"
)

type DNSGuardSnapshot struct {
	Adapters []DNSGuardAdapter `json:"adapters"`
}

type DNSGuardAdapter struct {
	Alias     string   `json:"alias"`
	Static    bool     `json:"static"`
	Servers   []string `json:"servers,omitempty"`
	V6Guarded bool     `json:"v6_guarded,omitempty"`
	V6Static  bool     `json:"v6_static,omitempty"`
	V6Servers []string `json:"v6_servers,omitempty"`
}

func GuardSystemDNS(string, bool) (*DNSGuardSnapshot, error) { return &DNSGuardSnapshot{}, nil }

func RestoreSystemDNS(string) error { return nil }

func LeakyIPv6Resolvers() []string { return nil }
