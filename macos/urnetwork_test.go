package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestURNetAPIFlowAndErrors(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())

	rememberURNetManaged(urNetProxy{
		ClientID:    "proxy-managed",
		ProviderID:  "prov-1",
		Country:     "US",
		ExitIP:      "198.51.100.25",
		OwnedByXEHN: true,
	})

	var findRound int
	var removedID string
	createMode := "ok"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/auth/code-login":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["auth_code"] != "code-123" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "bad code"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"by_jwt": "jwt-token-abc"})
		case "/account/api-key":
			if r.Header.Get("Authorization") != "Bearer jwt-token-abc" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"api_key": "api-secret-xyz"})
		case "/network/user":
			if r.Header.Get("Authorization") != "Bearer api-secret-xyz" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"network_user": map[string]string{
					"user_id":   "user-001",
					"user_auth": "resident@example.com",
				},
			})
		case "/network/provider-locations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"locations": []map[string]any{
					{"location_id": "loc-city", "location_type": "city", "country_code": "US", "name": "New York", "provider_count": 999},
					{"location_id": "loc-jp", "location_type": "country", "country_code": "jp", "name": "Japan", "provider_count": 120},
					{"location_id": "loc-us", "location_type": "country", "country_code": "us", "name": "United States", "provider_count": 450},
				},
			})
		case "/network/find-providers2":
			findRound++
			var req struct {
				Specs            []map[string]string `json:"specs"`
				Count            int                 `json:"count"`
				ExcludeClientIDs []string            `json:"exclude_client_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if findRound == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"providers": []map[string]any{
						{
							"client_id":                  "prov-a1",
							"tier":                       1,
							"estimated_bytes_per_second": 5_000_000,
							"location":                   map[string]string{"region": "CA", "city": "Los Angeles"},
							"reputation_failed_names":    []string{},
						},
						{
							"client_id":               "prov-a2",
							"tier":                    2,
							"reputation_failed_names": "datacenter",
						},
					},
				})
				return
			}
			if len(req.ExcludeClientIDs) != 2 {
				t.Fatalf("expected 2 excluded client IDs in round 2, got %v", req.ExcludeClientIDs)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"providers": []map[string]any{},
			})
		case "/network/proxies":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"plan": map[string]bool{"pro": true},
				"clients": []map[string]any{
					{
						"client_id":   "proxy-managed",
						"create_time": "2026-12-10T01:00:00Z",
						"proxy_client": map[string]any{
							"client_id":       "proxy-managed",
							"proxy_host":      "edge1.ur.io",
							"http_proxy_port": 8080,
							"https_proxy_port": 8443,
							"auth_token":      "tok-managed",
						},
					},
					{
						"client_id":   "proxy-external",
						"create_time": "2026-12-10T02:00:00Z",
						"proxy_client": map[string]any{
							"client_id":      "proxy-external",
							"http_proxy_url": "http://edge2.ur.io:8888",
							"auth_token":     "tok-external",
						},
					},
				},
			})
		case "/network/auth-client":
			switch createMode {
			case "ok":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"client_id": "proxy-new",
					"proxy_config_result": map[string]any{
						"client_id":       "proxy-new",
						"proxy_host":      "res1.ur.io",
						"http_proxy_port": 3128,
						"auth_token":      "tok-new",
					},
				})
			case "ratelimit":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"message": "account allows 5 new proxies a minute"},
				})
			case "slotlimit":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"message": "limit of 1 active proxy reached"},
				})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"message": "provider offline"},
				})
			}
		case "/network/remove-client":
			var req map[string]string
			_ = json.NewDecoder(r.Body).Decode(&req)
			removedID = req["client_id"]
			_ = json.NewEncoder(w).Encode(map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	api := newURNetAPI("", "", 5*time.Second)
	api.BaseURL = srv.URL

	jwt, err := api.CodeLogin(ctx, "code-123")
	if err != nil || jwt != "jwt-token-abc" {
		t.Fatalf("CodeLogin failed: jwt=%q err=%v", jwt, err)
	}
	key, err := api.CreateAPIKey(ctx, jwt)
	if err != nil || key != "api-secret-xyz" {
		t.Fatalf("CreateAPIKey failed: key=%q err=%v", key, err)
	}
	api.APIKey = key

	uid, label, err := api.NetworkUser(ctx)
	if err != nil || uid != "user-001" || label != "resident@example.com" {
		t.Fatalf("NetworkUser failed: uid=%q label=%q err=%v", uid, label, err)
	}

	locs, err := api.Locations(ctx)
	if err != nil {
		t.Fatalf("Locations failed: %v", err)
	}
	if len(locs) != 2 || locs[0].CountryCode != "US" || locs[1].CountryCode != "JP" {
		t.Fatalf("unexpected Locations sorting/filtering: %+v", locs)
	}

	provs, err := api.FindProviders(ctx, "loc-us", 50)
	if err != nil || len(provs) != 2 {
		t.Fatalf("FindProviders failed: len=%d err=%v", len(provs), err)
	}
	if len(provs[0].ReputationFailed) != 0 || len(provs[1].ReputationFailed) != 1 || provs[1].ReputationFailed[0] != "datacenter" {
		t.Fatalf("parseReputationFailed mismatch: %+v", provs)
	}

	status, err := api.ListProxies(ctx)
	if err != nil {
		t.Fatalf("ListProxies failed: %v", err)
	}
	if !status.Pro || status.SlotLimit != 20 || status.CreatePerMin != 20 || len(status.Proxies) != 2 {
		t.Fatalf("unexpected account status: %+v", status)
	}
	if !status.Proxies[0].OwnedByXEHN || status.Proxies[0].ExitIP != "198.51.100.25" {
		t.Fatalf("expected managed metadata merge for proxy-managed, got %+v", status.Proxies[0])
	}
	if status.Proxies[1].OwnedByXEHN || status.Proxies[1].Host != "edge2.ur.io" || status.Proxies[1].Port != 8888 {
		t.Fatalf("unexpected external proxy parsing: %+v", status.Proxies[1])
	}

	px, err := api.CreateProxy(ctx, map[string]any{"client_id": "prov-a1"})
	if err != nil || px.ClientID != "proxy-new" || px.Host != "res1.ur.io" || px.Port != 3128 || px.Token != "tok-new" {
		t.Fatalf("CreateProxy ok failed: px=%+v err=%v", px, err)
	}

	createMode = "ratelimit"
	_, err = api.CreateProxy(ctx, map[string]any{"client_id": "prov-a1"})
	if rl, ok := isURNetRateLimitErr(err); !ok || rl.PerMin != 5 {
		t.Fatalf("expected urNetRateLimitError(5), got %v", err)
	}

	createMode = "slotlimit"
	_, err = api.CreateProxy(ctx, map[string]any{"client_id": "prov-a1"})
	var sl *urNetSlotLimitError
	if err == nil || !strings.Contains(err.Error(), "1") {
		t.Fatalf("expected urNetSlotLimitError, got %v", err)
	}
	if sl = func() *urNetSlotLimitError {
		e, _ := err.(*urNetSlotLimitError)
		return e
	}(); sl == nil || sl.Cap != 1 {
		t.Fatalf("expected typed *urNetSlotLimitError{Cap:1}, got %T %v", err, err)
	}

	createMode = "other"
	_, err = api.CreateProxy(ctx, map[string]any{"client_id": "prov-a1"})
	if _, ok := err.(*urNetRejectError); !ok {
		t.Fatalf("expected *urNetRejectError, got %T %v", err, err)
	}

	if err := api.RemoveProxy(ctx, "proxy-managed"); err != nil {
		t.Fatalf("RemoveProxy failed: %v", err)
	}
	if removedID != "proxy-managed" {
		t.Fatalf("expected RemoveProxy client_id proxy-managed, got %q", removedID)
	}
	if m := loadURNetManaged(); len(m) != 0 {
		t.Fatalf("expected RemoveProxy to clean managed ledger, got %+v", m)
	}
}

func TestURNetAccountPersistenceAndMasking(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)

	secret := "urnet-live-api-key-987654"
	acct := &urNetAccount{
		UserID: "uid-42",
		Label:  "alice@example.com",
		APIKey: secret,
		Pro:    false,
	}
	if err := saveURNetAccount(acct); err != nil {
		t.Fatalf("saveURNetAccount: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(home, urNetAccountFileName))
	if err != nil {
		t.Fatalf("read saved account: %v", err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("raw API key must not be persisted verbatim on disk: %s", string(raw))
	}

	loaded, err := loadURNetAccount()
	if err != nil {
		t.Fatalf("loadURNetAccount: %v", err)
	}
	if loaded.APIKey != secret || loaded.SlotLimit != 1 || loaded.CreatePerMin != 5 {
		t.Fatalf("unexpected loaded account: %+v", loaded)
	}
	if masked := maskURNetLabel(loaded.Label); masked != "al******" || strings.Contains(masked, "example.com") {
		t.Fatalf("unexpected masked label: %q", masked)
	}

	if err := clearURNetAccount(); err != nil {
		t.Fatalf("clearURNetAccount: %v", err)
	}
	if _, err := loadURNetAccount(); err == nil {
		t.Fatal("expected loadURNetAccount error after clearURNetAccount")
	}
}

func TestRankURNetProviders(t *testing.T) {
	now := time.Now()
	provs := []urNetProvider{
		{ClientID: "badrep1-aaaa", Tier: 1, EstimatedBps: 9_000_000, ReputationFailed: []string{"datacenter"}},
		{ClientID: "dirty11-aaaa", Tier: 1, EstimatedBps: 9_000_000},
		{ClientID: "badbat1-0001", Tier: 1, EstimatedBps: 8_000_000}, // shares batch prefix badbat1 with >=2 recent failures and no ok
		{ClientID: "farm001-0001", Tier: 1, EstimatedBps: 9_000_000},
		{ClientID: "farm001-0002", Tier: 1, EstimatedBps: 9_000_000},
		{ClientID: "farm001-0003", Tier: 1, EstimatedBps: 9_000_000},
		{ClientID: "farm001-0004", Tier: 1, EstimatedBps: 9_000_000},
		{ClientID: "farm001-0005", Tier: 1, EstimatedBps: 9_000_000},
		{ClientID: "farm001-0006", Tier: 1, EstimatedBps: 9_000_000},
		{ClientID: "good002-aaaa", Tier: 2, EstimatedBps: 4_000_000},
		{ClientID: "good001-aaaa", Tier: 1, EstimatedBps: 2_000_000},
		{ClientID: "expired-aaaa", Tier: 1, EstimatedBps: 1_000_000},
	}
	cache := map[string]urNetProvCacheEntry{
		"dirty11-aaaa": {Kind: "dirty", At: now.Add(-1 * time.Hour)},
		"badbat1-0002": {Kind: "dead", At: now.Add(-2 * time.Hour)},
		"badbat1-0003": {Kind: "bad", At: now.Add(-3 * time.Hour)},
		"expired-aaaa": {Kind: "dead", At: now.Add(-48 * time.Hour)},
	}

	got := rankURNetProviders(provs, cache, now)
	for _, p := range got {
		if p.ClientID == "badrep1-aaaa" || p.ClientID == "dirty11-aaaa" || p.ClientID == "badbat1-0001" {
			t.Fatalf("provider %q should have been screened out", p.ClientID)
		}
	}
	if len(got) != 9 {
		t.Fatalf("expected 9 surviving providers, got %d (%+v)", len(got), got)
	}
	if got[0].ClientID != "good001-aaaa" || got[1].ClientID != "expired-aaaa" || got[2].ClientID != "good002-aaaa" {
		t.Fatalf("expected non-farm tier/bps ordering before farm batch, got %+v", got[:4])
	}
}

func TestRenderURNetConfigsAndGateTargets(t *testing.T) {
	proxy := &urNetProxy{
		ClientID: "client-us-1",
		Host:     "10.20.30.40",
		Port:     8443,
		Token:    "tok-secret",
		Country:  "US",
	}

	// Mode A: WARP + TUN + URnetwork (quarantined exit group + foreign DoH + dialer-proxy)
	optsA := options{
		proto:       protoWG,
		mixedPort:   7890,
		apiPort:     9090,
		mtu:         1280,
		tunMode:     true,
		proxyMode:   modeBypass,
		urnetMode:   true,
		urnetRegion: "US",
		urnetProxy:  proxy,
	}
	bA, err := renderClientConfig(optsA, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig Mode A: %v", err)
	}
	cfgA := string(bA)
	for _, want := range []string{
		`type: http`,
		`server: 10.20.30.40`,
		`port: 8443`,
		`username: "tok-secret"`,
		`password: "x"`,
		`tls: false`,
		`dialer-proxy: "WG WARP"`,
		`name: URNETWORK`,
		`respect-rules: true`,
		`https://8.8.8.8/dns-query`,
		`DOMAIN,api.ipify.org,URnetwork Exit`,
		`IP-CIDR,8.8.8.8/32,URnetwork Exit`,
	} {
		if !strings.Contains(cfgA, want) {
			t.Fatalf("Mode A URnetwork config missing %q:\n%s", want, cfgA)
		}
	}
	idxReject := strings.Index(cfgA, "- REJECT")
	idxURNet := strings.Index(cfgA, "- URnetwork Exit")
	if idxReject < 0 || idxURNet < 0 || idxReject > idxURNet {
		t.Fatalf("expected REJECT before URnetwork Exit in TUN quarantine group:\n%s", cfgA)
	}

	// Non-TUN Mode A must NOT put REJECT inside URNETWORK group.
	optsANoTun := optsA
	optsANoTun.tunMode = false
	bANoTun, err := renderClientConfig(optsANoTun, cachedEndpoint{Endpoint: "162.159.192.1:2408"}, protoRun{kind: kindWG, name: protoWG})
	if err != nil {
		t.Fatalf("renderClientConfig non-TUN: %v", err)
	}
	if strings.Contains(string(bANoTun), "- REJECT") {
		t.Fatalf("non-TUN URnetwork config should not emit quarantine REJECT:\n%s", string(bANoTun))
	}

	// Mode B: Subscription + TUN + URnetwork
	optsB := options{
		mixedPort:   7890,
		apiPort:     9090,
		mtu:         1280,
		tunMode:     true,
		proxyMode:   modeGlobal,
		connMode:    "subscription",
		activeProxy: "node-a",
		customProxies: []ProxySpec{
			{Name: "node-a", Type: "ss", Fields: map[string]any{
				"server": "1.2.3.4", "port": 8388, "cipher": "aes-128-gcm", "password": "pw",
			}},
		},
		urnetMode:   true,
		urnetRegion: "US",
		urnetProxy:  proxy,
	}
	bB, err := renderSubscriptionConfig(optsB)
	if err != nil {
		t.Fatalf("renderSubscriptionConfig Mode B: %v", err)
	}
	cfgB := string(bB)
	for _, want := range []string{
		`dialer-proxy: "node-a"`,
		`name: SUB-EXIT`,
		`- REJECT`,
		`- URnetwork Exit`,
		`respect-rules: true`,
		`https://8.8.8.8/dns-query`,
	} {
		if !strings.Contains(cfgB, want) {
			t.Fatalf("Mode B URnetwork config missing %q:\n%s", want, cfgB)
		}
	}

	if g, p := gateQuarantineTarget(optsA); g != mihomoURNetGroup || p != mihomoURNetName {
		t.Fatalf("Mode A quarantine target = (%q, %q)", g, p)
	}
	if g, p := gateQuarantineTarget(optsB); g != subExitGroup || p != mihomoURNetName {
		t.Fatalf("Mode B quarantine target = (%q, %q)", g, p)
	}

	if err := runConnectURNet(context.Background(), options{proto: protoWWarp}); err == nil {
		t.Fatal("expected runConnectURNet to reject chained protoWWarp")
	}
}

func TestURNetSettingsNormalizeAndStateRoundTrip(t *testing.T) {
	s := clientSettings{
		Proto:        protoWG,
		CaptureMode:  captureProxy,
		IPFamily:     famV6,
		OpenVPN:      true,
		URNet:        true,
		URNetRegion:  " jp ",
		URNetProxyID: " pid-9 ",
	}
	s.normalize()
	activeCount := 0
	for _, b := range []bool{s.Psiphon, s.OpenVPN, s.URNet} {
		if b {
			activeCount++
		}
	}
	if activeCount > 1 {
		t.Fatalf("expected mutual exclusion across exits, got psiphon=%v openvpn=%v urnet=%v", s.Psiphon, s.OpenVPN, s.URNet)
	}
	if s.URNet || s.URNetRegion != "" || s.URNetProxyID != "" {
		t.Fatalf("expected deprecated URNet fields cleared, got urnet=%v region=%q proxy=%q", s.URNet, s.URNetRegion, s.URNetProxyID)
	}

	s2 := clientSettings{
		Proto:    protoWG,
		IPFamily: famBoth,
		URNet:    true,
	}
	s2.normalize()
	if s2.URNet {
		t.Fatalf("expected deprecated URNet forcibly disabled, got urnet=%v", s2.URNet)
	}

	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	st := clientState{
		Proto:       protoAWG,
		TUN:         true,
		SubMode:     true,
		Family:      famBoth,
		URNetMode:   true,
		URNetRegion: "US",
		URNetProxy: &urNetProxy{
			ClientID: "pid-9",
			Host:     "10.20.30.40",
			Port:     8443,
			Token:    "tok-secret",
			Country:  "US",
		},
	}
	opts := optionsFromState(st)
	if !opts.urnetMode || opts.urnetRegion != "US" || opts.urnetProxy == nil || opts.urnetProxy.ClientID != "pid-9" {
		t.Fatalf("optionsFromState lost URnetwork fields: %+v", opts)
	}
	if opts.family != famV4 || opts.ipv6 || opts.connMode != "subscription" {
		t.Fatalf("optionsFromState unexpected family/connMode: family=%q ipv6=%v connMode=%q", opts.family, opts.ipv6, opts.connMode)
	}
}
