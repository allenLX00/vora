package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProtonCaptchaProxyDropsCSP(t *testing.T) {
	// Proton's captcha page ships a CSP written for https://vpn.proton.me
	// (frame-ancestors / frame-src https: / connect-src https: wss:). Served
	// from http://127.0.0.1 the page's own relative iframe turns http: and is
	// blocked by frame-src, so the proxy must not forward the policy at all.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-src https:; connect-src https: wss:; frame-ancestors https://vpn.proton.me;")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>captcha</html>"))
	}))
	defer upstream.Close()

	api := &protonAPIClient{httpClient: &http.Client{Timeout: 5 * time.Second}, baseURL: upstream.URL}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/core/v4/captcha?Token=T", nil)
	proxyProtonCaptchaRequest(rec, req, api, upstream.URL)
	resp := rec.Result()
	defer resp.Body.Close()

	if csp := resp.Header.Get("Content-Security-Policy"); csp != "" {
		t.Fatalf("CSP must be dropped, got %q", csp)
	}
	if xfo := resp.Header.Get("X-Frame-Options"); xfo != "" {
		t.Fatalf("X-Frame-Options must be dropped, got %q", xfo)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("other headers must pass through, got Content-Type %q", ct)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "<html>captcha</html>" {
		t.Fatalf("body not forwarded: %q", body)
	}
}

func TestProtonCaptchaProxyForwardsPcaptchaHeader(t *testing.T) {
	var got string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("pcaptcha")
		_, _ = w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	api := &protonAPIClient{httpClient: &http.Client{Timeout: 5 * time.Second}, baseURL: upstream.URL}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/captcha/v1/api/validate?token=t", nil)
	req.Header.Set("pcaptcha", `{"answers":[1,2]}`)
	proxyProtonCaptchaRequest(rec, req, api, upstream.URL)
	if got != `{"answers":[1,2]}` {
		t.Fatalf("pcaptcha header not forwarded: %q", got)
	}
}

func TestProtonCaptchaDismissedWindowAbortsWait(t *testing.T) {
	hv := &protonHumanVerifyError{Token: "HV_TEST_TOKEN"}
	gone := make(chan struct{})
	close(gone)
	_, err := solveProtonCaptchaInBrowser(context.Background(), &protonAPIClient{}, hv,
		func(string) <-chan struct{} { return gone })
	if err == nil || !strings.Contains(err.Error(), "已关闭") {
		t.Fatalf("want dismissed-window error, got %v", err)
	}
}

func TestProtonGuest9001CaptchaRetryFlow(t *testing.T) {
	var credCalls atomic.Int32
	var gotHVToken, gotHVType string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/v4/sessions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Code":1000,"UID":"u1","AccessToken":"t1","RefreshToken":"r1"}`))
		case "/auth/v4/credentialless":
			n := credCalls.Add(1)
			if n == 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"Code":9001,"Error":"Human verification required","Details":{"HumanVerificationMethods":["captcha"],"HumanVerificationToken":"HV_TEST_TOKEN"}}`))
				return
			}
			gotHVToken = r.Header.Get("x-pm-human-verification-token")
			gotHVType = r.Header.Get("x-pm-human-verification-token-type")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Code":1000,"UID":"u2","UserID":"usr2","AccessToken":"t2","RefreshToken":"r2"}`))
		case "/core/v4/captcha":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors https://vpn.proton.me;")
			_, _ = w.Write([]byte(`<html><body>MOCK PROTON CAPTCHA</body></html>`))
		case "/auth/v4/scopes":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Code":1000,"Scopes":["vpn"]}`))
		case "/vpn/v1/certificate":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Code":1000,"Certificate":"-----BEGIN CERTIFICATE-----\nMOCK\n-----END CERTIFICATE-----","ExpirationTime":4102444800,"RefreshTime":4102440000}`))
		case "/vpn/v2/logicals":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Code":1000,"LogicalServers":[{"ID":"s1","Name":"JP-FREE#1","ExitCountry":"JP","City":"Tokyo","Tier":0,"Load":20,"Score":1.0,"Status":1,"Servers":[{"EntryIP":"1.2.3.4","X25519PublicKey":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","Domain":"jp-1.protonvpn.net","Status":1}]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origOpener := protonCaptchaOpener
	defer func() { protonCaptchaOpener = origOpener }()

	protonCaptchaOpener = func(localURL string) <-chan struct{} {
		go func() {
			// 1. Verify proxied captcha pages carry no CSP (frame-src would
			// block the local http:// iframe).
			resp, err := http.Get(localURL + "core/v4/captcha?Token=HV_TEST_TOKEN&ForceWebMessaging=1")
			if err == nil {
				csp := resp.Header.Get("Content-Security-Policy")
				_, _ = io.ReadAll(resp.Body)
				resp.Body.Close()
				if csp != "" {
					t.Errorf("proxied captcha must drop CSP, got %q", csp)
				}
			}
			// 2. Simulate browser postMessage callback posting solved captcha token.
			body, _ := json.Marshal(map[string]string{"token": "HV_TEST_TOKEN:SOLVED_OK"})
			r2, err := http.Post(localURL+"done", "application/json", bytes.NewReader(body))
			if err == nil {
				r2.Body.Close()
			}
		}()
		return nil
	}

	tmp := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", tmp)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	acct, servers, err := loginProtonGuestWithBase(ctx, srv.URL, "")
	if err != nil {
		t.Fatalf("loginProtonGuestWithBase with 9001 captcha retry failed: %v", err)
	}
	if credCalls.Load() != 2 {
		t.Fatalf("expected 2 calls to /auth/v4/credentialless (initial 9001 + retry), got %d", credCalls.Load())
	}
	if gotHVToken != "HV_TEST_TOKEN:SOLVED_OK" || gotHVType != "captcha" {
		t.Fatalf("unexpected HV headers: token=%q type=%q", gotHVToken, gotHVType)
	}
	if acct == nil || !acct.IsGuest || len(servers) != 1 {
		t.Fatalf("unexpected guest result: acct=%+v servers=%d", acct, len(servers))
	}
}
