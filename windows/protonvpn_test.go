package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeriveProtonKeysFromSeed(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	seedB64, wgPrivB64, spkiPEM, err := deriveProtonKeysFromSeed(seed)
	if err != nil {
		t.Fatalf("deriveProtonKeysFromSeed failed: %v", err)
	}
	if seedB64 != base64.StdEncoding.EncodeToString(seed) {
		t.Fatalf("unexpected seedB64")
	}
	wgPriv, err := base64.StdEncoding.DecodeString(wgPrivB64)
	if err != nil || len(wgPriv) != 32 {
		t.Fatalf("expected 32-byte X25519 key, got len=%d err=%v", len(wgPriv), err)
	}
	// RFC 7748 clamping invariants
	if wgPriv[0]&7 != 0 || wgPriv[31]&128 != 0 || wgPriv[31]&64 == 0 {
		t.Fatalf("X25519 key not properly clamped: [0]=0x%02x [31]=0x%02x", wgPriv[0], wgPriv[31])
	}
	blk, _ := pem.Decode([]byte(spkiPEM))
	if blk == nil || blk.Type != "PUBLIC KEY" {
		t.Fatalf("invalid SPKI PEM: %q", spkiPEM)
	}
	pub, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	if _, ok := pub.(ed25519.PublicKey); !ok {
		t.Fatalf("expected ed25519.PublicKey, got %T", pub)
	}
}

func TestProtonRootCAPool(t *testing.T) {
	pool, err := protonRootCAPool()
	if err != nil || pool == nil {
		t.Fatalf("protonRootCAPool failed: %v", err)
	}
}

func TestProtonAgentFrameAndStatus(t *testing.T) {
	var buf bytes.Buffer
	req := map[string]any{"status-get": map[string]any{"features-statistics": false}}
	if err := writeProtonAgentFrame(&buf, req); err != nil {
		t.Fatalf("writeProtonAgentFrame: %v", err)
	}
	got, err := readProtonAgentFrame(&buf)
	if err != nil {
		t.Fatalf("readProtonAgentFrame: %v", err)
	}
	if _, ok := got["status-get"]; !ok {
		t.Fatalf("missing status-get key in decoded frame: %#v", got)
	}

	ok, err := parseProtonAgentStatus(map[string]any{
		"status": map[string]any{"state": "connected"},
	})
	if err != nil || !ok {
		t.Fatalf("expected connected=true, err=nil; got ok=%v err=%v", ok, err)
	}

	ok, err = parseProtonAgentStatus(map[string]any{
		"status": map[string]any{
			"state":  "hard-jailed",
			"reason": map[string]any{"code": float64(86202), "description": "certificate expired"},
		},
	})
	if err == nil || ok {
		t.Fatalf("expected error for hard-jailed state, got ok=%v err=%v", ok, err)
	}
}

func TestParseProtonWGConf(t *testing.T) {
	sample := `
[Interface]
# Key for JP-FREE#12
PrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
Address = 10.2.0.2/32
DNS = 10.2.0.1

[Peer]
# JP-FREE#12
PublicKey = BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=
AllowedIPs = 0.0.0.0/0
Endpoint = 198.51.100.10:51820
`
	cfg, err := parseProtonWGConf(sample)
	if err != nil {
		t.Fatalf("parseProtonWGConf failed: %v", err)
	}
	if cfg.EntryIP != "198.51.100.10" || cfg.Port != 51820 || cfg.ClientIP != "10.2.0.2" {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
	if cfg.PrivateKey != "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" || cfg.PublicKey != "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=" {
		t.Fatalf("keys mismatch: %+v", cfg)
	}
	if _, err := parseProtonWGConf("[Interface]\nAddress=10.2.0.2/32\n"); err == nil {
		t.Fatalf("expected error on incomplete .conf")
	}
}

func TestSelectProtonServerAndCandidates(t *testing.T) {
	srvs := []protonServer{
		{ID: "s1", Name: "US-FREE#1", ExitCountry: "US", Load: 80, Score: 3.0, Status: 1, EntryIP: "198.51.100.1", PublicKey: "pk1", Port: 51820},
		{ID: "s2", Name: "JP-FREE#2", ExitCountry: "JP", Load: 20, Score: 1.2, Status: 1, EntryIP: "198.51.100.2", PublicKey: "pk2", Port: 51820},
		{ID: "s3", Name: "JP-FREE#3", ExitCountry: "JP", Load: 45, Score: 2.1, Status: 1, EntryIP: "198.51.100.3", PublicKey: "pk3", Port: 51820},
	}
	got, err := selectProtonServer(srvs, "JP", "")
	if err != nil || got.ID != "s2" {
		t.Fatalf("expected s2 for JP, got %+v err=%v", got, err)
	}
	got, err = selectProtonServer(srvs, "", "s1")
	if err != nil || got.ID != "s1" {
		t.Fatalf("expected pinned s1, got %+v err=%v", got, err)
	}
	cands, err := buildProtonServerCandidates(srvs, "JP", "")
	if err != nil || len(cands) != 2 || cands[0].ID != "s2" || cands[1].ID != "s3" {
		t.Fatalf("unexpected JP candidates: %+v err=%v", cands, err)
	}
}

func TestRenderClientConfigProtonChain(t *testing.T) {
	opts := defaultConnectOptions(protoWG, false, false)
	opts.protonMode = true
	opts.proxyMode = modeBypass
	opts.protonWG = &protonWGConfig{
		ServerName: "JP-FREE#2",
		Country:    "JP",
		EntryIP:    "198.51.100.2",
		Port:       51820,
		PublicKey:  "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
		PrivateKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		ClientIP:   "10.2.0.2",
		Domain:     "node-jp-02.protonvpn.net",
	}
	ce := cachedEndpoint{Endpoint: "162.159.192.1:2408"}
	run := protoRun{name: protoWG}

	raw, err := renderClientConfig(opts, ce, run)
	if err != nil {
		t.Fatalf("renderClientConfig(proton): %v", err)
	}
	yml := string(raw)
	for _, want := range []string{
		`name: "Proton Exit"`,
		"type: wireguard",
		`dialer-proxy: "WG WARP"`,
		"name: PROTON",
		"IP-CIDR,10.2.0.1/32,Proton Exit,no-resolve",
	} {
		if !strings.Contains(yml, want) {
			t.Fatalf("rendered Proton config missing %q:\n%s", want, yml)
		}
	}
	idxAgent := strings.Index(yml, "IP-CIDR,10.2.0.1/32,Proton Exit,no-resolve")
	idxPriv := strings.Index(yml, "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve")
	if idxPriv != -1 && idxAgent > idxPriv {
		t.Fatalf("local-agent 10.2.0.1/32 rule must appear before 10.0.0.0/8 DIRECT")
	}
}

func TestSettingsProtonMutualExclusivityAndURNetDisabled(t *testing.T) {
	s := defaultSettings()
	s.URNet = true
	s.URNetRegion = "US"
	s.Proton = true
	s.ProtonRegion = "jp"
	s.normalize()
	if s.URNet || s.URNetRegion != "" {
		t.Fatalf("expected URNet forcibly disabled, got %+v", s)
	}
	if !s.Proton || s.ProtonRegion != "JP" || s.IPFamily != famV4 {
		t.Fatalf("unexpected Proton normalized settings: %+v", s)
	}
	s.Psiphon = true
	s.normalize()
	if s.Proton || !s.Psiphon {
		t.Fatalf("expected Psiphon to clear Proton, got %+v", s)
	}
}

func TestLoginProtonGuest(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var seenSessions, seenCredentialless, seenScopes, seenLogicals bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/v4/sessions":
			seenSessions = true
			if r.Header.Get("x-pm-appversion") != protonAppVersion {
				t.Errorf("unexpected appversion: %q", r.Header.Get("x-pm-appversion"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code":         1000,
				"UID":          "unauth-uid",
				"AccessToken":  "unauth-tok",
				"RefreshToken": "unauth-ref",
			})
		case "/auth/v4/credentialless":
			seenCredentialless = true
			if r.Header.Get("x-pm-uid") != "unauth-uid" {
				t.Errorf("missing unauth uid header: %q", r.Header.Get("x-pm-uid"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code":         1000,
				"UserID":       "guest-user-1",
				"UID":          "guest-uid-1",
				"AccessToken":  "guest-tok-1",
				"RefreshToken": "guest-ref-1",
				"Scopes":       []string{"full", "nondelinquent"},
			})
		case "/auth/v4/scopes":
			seenScopes = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code":   1000,
				"Scopes": []string{"full"},
			})
		case "/vpn/v1/certificate":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code":           1000,
				"Certificate":    "-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----",
				"ExpirationTime": 1999999999,
				"RefreshTime":    1999990000,
			})
		case "/vpn/v2/logicals":
			seenLogicals = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code": 1000,
				"LogicalServers": []map[string]any{
					{
						"ID":          "srv-jp-free-1",
						"Name":        "JP-FREE#1",
						"ExitCountry": "JP",
						"City":        "Tokyo",
						"Tier":        0,
						"Load":        24,
						"Score":       1.2,
						"Status":      1,
						"Servers": []map[string]any{
							{
								"EntryIP":         "185.159.157.10",
								"Domain":          "node-jp-01.protonvpn.net",
								"X25519PublicKey": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
								"Status":          1,
								"EntryPerProtocol": map[string]any{
									"WireGuardUDP": map[string]any{
										"IPv4":  "185.159.157.10",
										"Ports": []int{51820},
									},
								},
							},
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct, servers, err := loginProtonGuestWithBase(context.Background(), srv.URL, "")
	if err != nil {
		t.Fatalf("loginProtonGuestWithBase failed: %v", err)
	}
	if !seenSessions || !seenCredentialless || !seenScopes || !seenLogicals {
		t.Fatalf("missing guest flow steps: sessions=%v credentialless=%v scopes=%v logicals=%v",
			seenSessions, seenCredentialless, seenScopes, seenLogicals)
	}
	if !acct.IsGuest || acct.MaxTier != 0 || acct.UID != "guest-uid-1" {
		t.Fatalf("unexpected guest account: %+v", acct)
	}
	if len(servers) != 1 || servers[0].Name != "JP-FREE#1" {
		t.Fatalf("unexpected servers: %+v", servers)
	}
}
