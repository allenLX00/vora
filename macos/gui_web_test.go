//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestWebServer(t *testing.T) (*webController, *httptest.Server, *http.Client) {
	t.Helper()
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	ctrl, err := newWebController(context.Background(), options{webNoOpen: true})
	if err != nil {
		t.Fatalf("newWebController: %v", err)
	}
	t.Cleanup(ctrl.shutdown)

	mux := http.NewServeMux()
	ctrl.registerRoutes(mux)
	ts := httptest.NewServer(ctrl.securityMiddleware(mux))
	t.Cleanup(ts.Close)
	ctrl.listenAddr = strings.TrimPrefix(ts.URL, "http://")

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return ctrl, ts, client
}

func TestWebGUISecurityAndStaticAssets(t *testing.T) {
	ctrl, ts, client := newTestWebServer(t)

	// 1. Unauthenticated /api/state -> 401
	resp, err := http.Get(ts.URL + "/api/state")
	if err != nil {
		t.Fatalf("GET /api/state: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", resp.StatusCode)
	}

	// 2. Non-loopback Host -> 403
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/state", nil)
	req.Host = "evil.example:8080"
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Host spoof check: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad host status = %d, want 403", resp.StatusCode)
	}

	// 3. Cross-origin request -> 403
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/state?token="+ctrl.token, nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Origin check: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad origin status = %d, want 403", resp.StatusCode)
	}

	// 4. Token exchange -> 302 redirect + HttpOnly SameSite=Strict cookie
	resp, err = client.Get(ts.URL + "/?token=" + ctrl.token)
	if err != nil {
		t.Fatalf("token exchange: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" {
		t.Fatalf("redirect status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	var gotCookie *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == "xehn_sid" {
			gotCookie = ck
		}
	}
	if gotCookie == nil || !gotCookie.HttpOnly || gotCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected xehn_sid cookie: %+v", gotCookie)
	}

	// 4b. Token exchange with ?native=1 preserves native query param
	resp, err = client.Get(ts.URL + "/?token=" + ctrl.token + "&native=1")
	if err != nil {
		t.Fatalf("native token exchange: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/?native=1" {
		t.Fatalf("native redirect status=%d location=%q, want /?native=1", resp.StatusCode, resp.Header.Get("Location"))
	}

	// 5. Embedded static assets + font MIME checks
	checks := []struct {
		path string
		want string
	}{
		{"/", "text/html"},
		{"/styles.css", "text/css"},
		{"/app.js", "application/javascript"},
		{"/i18n.js", "application/javascript"},
		{"/ring.js", "application/javascript"},
		{"/chart.js", "application/javascript"},
		{"/assets/fonts/SpaceGrotesk-Medium.ttf", "font/ttf"},
		{"/assets/branding/usque-ui-icon.png", "image/png"},
		{"/assets/icons/openvpn.svg", "image/svg+xml"},
	}
	for _, tc := range checks {
		r, err := client.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d", tc.path, r.StatusCode)
		}
		if ct := r.Header.Get("Content-Type"); !strings.Contains(ct, tc.want) {
			t.Fatalf("GET %s Content-Type=%q, want containing %q", tc.path, ct, tc.want)
		}
		if len(b) == 0 {
			t.Fatalf("GET %s empty body", tc.path)
		}
	}
}

func TestWebGUIStateSettingsSubscriptionsAndSSE(t *testing.T) {
	ctrl, ts, client := newTestWebServer(t)

	// Authenticate cookie jar
	resp, err := client.Get(ts.URL + "/?token=" + ctrl.token)
	if err != nil {
		t.Fatalf("auth: %v", err)
	}
	resp.Body.Close()

	// Verify /api/state schema
	resp, err = client.Get(ts.URL + "/api/state")
	if err != nil {
		t.Fatalf("GET /api/state: %v", err)
	}
	var st map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		resp.Body.Close()
		t.Fatalf("decode state: %v", err)
	}
	resp.Body.Close()
	for _, k := range []string{"version", "phase", "settings", "core", "subs", "vpngate", "proton", "session"} {
		if _, ok := st[k]; !ok {
			t.Fatalf("missing state field %q", k)
		}
	}

	// Update settings via PUT /api/settings & confirm persistence
	patch := `{"theme":"dark","lang":"en","mixedPort":7899,"proxyMode":"global","allowLan":true}`
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/settings", strings.NewReader(patch))
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("PUT /api/settings: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/settings status=%d", resp.StatusCode)
	}
	saved := loadSettings()
	if saved.Theme != "dark" || saved.Lang != "en" || saved.MixedPort != 7899 || saved.ProxyMode != "global" || !saved.AllowLan {
		t.Fatalf("persisted settings mismatch: %+v", saved)
	}

	// Import text subscription node -> verify -> rename -> delete
	impBody := map[string]string{
		"kind":  "text",
		"name":  "TestUnitSub",
		"group": "Lab",
		"text":  "vless://11111111-1111-1111-1111-111111111111@198.51.100.10:443?encryption=none&security=tls#US-Edge",
	}
	rawImp, _ := json.Marshal(impBody)
	resp, err = client.Post(ts.URL+"/api/subs/import", "application/json", bytes.NewReader(rawImp))
	if err != nil {
		t.Fatalf("POST /api/subs/import: %v", err)
	}
	var impResp struct {
		OK    bool     `json:"ok"`
		State apiState `json:"state"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&impResp); err != nil {
		resp.Body.Close()
		t.Fatalf("decode import: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !impResp.OK {
		t.Fatalf("import failed status=%d", resp.StatusCode)
	}
	afterImp := loadSettings()
	if len(afterImp.SubSources) != 1 || len(afterImp.CustomProxies) != 1 || afterImp.CustomProxies[0].Name != "US-Edge" {
		t.Fatalf("unexpected imported state: sources=%d nodes=%d", len(afterImp.SubSources), len(afterImp.CustomProxies))
	}
	subID := afterImp.SubSources[0].ID

	// Rename subscription source via PUT /api/subs/{id}
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/subs/"+subID, strings.NewReader(`{"name":"RenamedSub","group":"Prod"}`))
	putReq.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(putReq)
	if err != nil {
		t.Fatalf("PUT /api/subs: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/subs status=%d", resp.StatusCode)
	}

	// Delete subscription via DELETE /api/subs/{id}
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/subs/"+subID, nil)
	resp, err = client.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /api/subs: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/subs status=%d", resp.StatusCode)
	}
	afterDel := loadSettings()
	if len(afterDel.SubSources) != 0 || len(afterDel.CustomProxies) != 0 {
		t.Fatalf("subscription not deleted: %+v", afterDel)
	}

	// SSE stream immediately emits initial `event: state`
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	resp, err = client.Do(sseReq)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	gotEvent := false
	gotData := false
	for sc.Scan() {
		line := sc.Text()
		if line == "event: state" {
			gotEvent = true
		}
		if strings.HasPrefix(line, "data: {") {
			gotData = true
			break
		}
	}
	if !gotEvent || !gotData {
		t.Fatalf("SSE did not emit initial state event (event=%v data=%v err=%v)", gotEvent, gotData, sc.Err())
	}
}
