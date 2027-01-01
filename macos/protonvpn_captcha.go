package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// protonCaptchaOpener opens the local Captcha bridge page for the user. On
// Windows it shows the page in an in-app WebView2 window and returns a channel
// that is closed once that window is gone; a nil channel means the page went
// somewhere the driver cannot observe (the system browser fallback), so it
// only waits for the callback or the timeout.
var protonCaptchaOpener func(url string) <-chan struct{}

// protonCaptchaCloser, when set by the platform opener, closes the page it
// brought up (the in-app window) after the callback or on timeout.
var protonCaptchaCloser func()

// protonHumanVerifyError carries the parsed Code 9001 challenge details.
type protonHumanVerifyError struct {
	Token   string
	Methods []string
	WebURL  string
	Message string
}

func (e *protonHumanVerifyError) Error() string {
	if e == nil {
		return errProtonHumanVerify.Error()
	}
	if strings.TrimSpace(e.Message) != "" {
		return fmt.Sprintf("proton: 需要完成 Captcha 人机验证（代码 9001：%s）", strings.TrimSpace(e.Message))
	}
	return errProtonHumanVerify.Error()
}

func (e *protonHumanVerifyError) Unwrap() error {
	return errProtonHumanVerify
}

// solveProtonCaptchaInBrowser starts an ephemeral localhost HTTP server that
// proxies Proton's official /core/v4/captcha page (reusing api's anti-censorship
// transport or active proxy) inside an iframe, listens for Proton's pm_captcha
// postMessage callback, and returns the solved "<hvToken>:<captchaResponse>"
// token automatically — without any email/SMS prompt.
//
// openBrowser shows the page (in-app WebView2 window on Windows, system
// browser fallback) and may return a channel that is closed when the user
// dismisses it without solving.
func solveProtonCaptchaInBrowser(ctx context.Context, api *protonAPIClient, hv *protonHumanVerifyError, openBrowser func(string) <-chan struct{}) (string, error) {
	if hv == nil || strings.TrimSpace(hv.Token) == "" {
		return "", errProtonHumanVerify
	}
	if openBrowser == nil {
		return "", hv
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("启动本地人机验证服务失败: %w", err)
	}

	apiBase := strings.TrimRight(api.baseURL, "/")
	if apiBase == "" {
		apiBase = protonAPIBase
	}

	tokenCh := make(chan string, 1)
	var once sync.Once
	deliver := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			return
		}
		once.Do(func() { tokenCh <- tok })
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			// Proxy any sub-path requested by the Proton captcha iframe to apiBase.
			proxyProtonCaptchaRequest(w, r, api, apiBase)
			return
		}
		iframeSrc := "/core/v4/captcha?Token=" + url.QueryEscape(hv.Token) + "&ForceWebMessaging=1&Theme=dark"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = fmt.Fprintf(w, protonCaptchaWrapperHTML, html.EscapeString(iframeSrc))
	})

	mux.HandleFunc("/done", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var payload struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&payload); err != nil || strings.TrimSpace(payload.Token) == "" {
			http.Error(w, "missing token", http.StatusBadRequest)
			return
		}
		deliver(payload.Token)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		_ = ln.Close()
	}()

	localURL := "http://" + ln.Addr().String() + "/"
	dismissed := openBrowser(localURL)

	waitCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	select {
	case solved := <-tokenCh:
		closeProtonCaptchaPage()
		return solved, nil
	case <-dismissed:
		return "", errors.New("proton: 人机验证窗口已关闭，未完成验证")
	case <-waitCtx.Done():
		closeProtonCaptchaPage()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("proton: 等待浏览器完成 Captcha 人机验证超时，请重试")
	}
}

// closeProtonCaptchaPage tears down whatever the opener brought up for this
// challenge (the in-app WebView2 window on Windows). No-op otherwise.
func closeProtonCaptchaPage() {
	if protonCaptchaCloser != nil {
		protonCaptchaCloser()
	}
}

func proxyProtonCaptchaRequest(w http.ResponseWriter, r *http.Request, api *protonAPIClient, apiBase string) {
	targetURL := apiBase + r.URL.RequestURI()
	req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	req.Header.Set("User-Agent", protonUserAgent)
	req.Header.Set("x-pm-appversion", protonAppVersion)
	req.Header.Set("x-pm-locale", "en_US")
	if ct := r.Header.Get("Content-Type"); ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if acc := r.Header.Get("Accept"); acc != "" {
		req.Header.Set("Accept", acc)
	}
	// The captcha widget sends the solved answers in the pcaptcha header on
	// /captcha/v1/api/validate; dropping it makes every solved puzzle come
	// back as "not verified".
	if pc := r.Header.Get("pcaptcha"); pc != "" {
		req.Header.Set("pcaptcha", pc)
	}
	if api.uid != "" {
		req.Header.Set("x-pm-uid", api.uid)
	}
	if api.accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+api.accessToken)
	}

	resp, err := api.httpClient.Do(req)
	if err != nil {
		http.Error(w, "无法连接 Proton Captcha 服务: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vals := range resp.Header {
		lk := strings.ToLower(k)
		// The captcha pages ship a CSP written for https://vpn.proton.me:
		//   frame-ancestors https://vpn.proton.me ...; frame-src https:;
		//   connect-src https: wss:;
		// Served from http://127.0.0.1 the page's own relative iframe
		// (…/captcha/v1/assets/) becomes an http: URL, so frame-src blocks it
		// ("已阻止此内容") and connect-src blocks its XHRs. Drop the policy —
		// stripping only frame-ancestors left the other directives in force.
		if lk == "x-frame-options" || lk == "content-security-policy" ||
			lk == "content-security-policy-report-only" ||
			lk == "content-length" || lk == "transfer-encoding" {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

const protonCaptchaWrapperHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>XEHN · Proton VPN 人机验证</title>
<style>
  :root { color-scheme: dark; }
  body {
    margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
    background: #0d1117; color: #e6edf3; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  }
  .card {
    width: min(460px, 94vw); background: #161b22; border: 1px solid #30363d;
    border-radius: 14px; padding: 20px 22px; box-shadow: 0 18px 48px rgba(0,0,0,.45);
  }
  h1 { margin: 0 0 6px; font-size: 17px; font-weight: 600; }
  p { margin: 0 0 14px; font-size: 13px; color: #8b949e; line-height: 1.5; }
  iframe {
    width: 100%%; min-height: 480px; border: 0; border-radius: 10px; background: #1c2128; display: block;
  }
  .ok {
    display: none; padding: 18px; border-radius: 10px; background: rgba(46,160,67,.14);
    border: 1px solid rgba(46,160,67,.45); color: #3fb950; font-size: 14px; text-align: center;
  }
</style>
</head>
<body>
<div class="card">
  <h1>Proton VPN 人机验证</h1>
  <p id="hint">请完成下方 Proton Captcha 拼图验证，完成后将自动返回 XEHN 客户端继续连接。</p>
  <div id="ok" class="ok">验证已通过，正在自动继续登录，您可以关闭此页面。</div>
  <iframe id="cap" src="%s" allow="clipboard-read; clipboard-write"></iframe>
</div>
<script>
(function() {
  var sent = false;
  var frame = document.getElementById('cap');
  function submitToken(tok) {
    if (sent || !tok) return;
    sent = true;
    fetch('/done', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({token: tok})
    }).then(function() {
      frame.style.display = 'none';
      document.getElementById('hint').style.display = 'none';
      document.getElementById('ok').style.display = 'block';
    });
  }
  window.addEventListener('message', function(ev) {
    var d = ev && ev.data;
    if (!d || typeof d !== 'object') return;
    if (d.type === 'pm_height' && d.height > 100) {
      frame.style.height = (d.height + 24) + 'px';
    } else if (d.type === 'pm_captcha' && d.token) {
      submitToken(d.token);
    } else if (d.type === 'HUMAN_VERIFICATION_SUCCESS' && d.payload && d.payload.token) {
      submitToken(d.payload.token);
    }
  });
})();
</script>
</body>
</html>`
