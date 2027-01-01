//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"

	webview2 "github.com/jchv/go-webview2"
)

// In-app Proton captcha window.
//
// XEHN's own window is a walk/GDI surface with no browser engine inside it;
// Proton's 9001 human verification is a JS page (verify.proton.me → its
// captcha iframe), so the bridge page has to be rendered by a real engine.
// This host shows the local bridge (http://127.0.0.1:<port>/) in a WebView2
// window owned by this process — the same approach usque-app takes — instead
// of throwing a browser tab at the user. When the WebView2 runtime is missing
// it falls back to the system browser the old path used.
var (
	captchaWinMu sync.Mutex
	captchaWin   webview2.WebView
)

// openProtonCaptchaWindow shows url in an in-app WebView2 window and returns
// immediately. The returned channel is closed when the window is gone (the
// user closed it, or closeProtonCaptchaWindow tore it down). A nil channel is
// returned when the page went to the system browser instead: the caller then
// only waits for the bridge callback.
func openProtonCaptchaWindow(url string) <-chan struct{} {
	gone := make(chan struct{})

	// The walk UI thread is busy with the main window's message loop, so the
	// captcha window gets its own OS thread and message loop.
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		fellBack := false
		defer func() {
			// A WebView2 failure (missing runtime, COM error, panic) must never
			// take the app down: fall back to the browser instead.
			if r := recover(); r != nil && !fellBack {
				fellBack = true
				openURL(url)
			}
			if !fellBack {
				close(gone)
			}
		}()

		w := newCaptchaWebView()
		if w == nil {
			fellBack = true
			openURL(url)
			return
		}

		captchaWinMu.Lock()
		captchaWin = w
		captchaWinMu.Unlock()

		w.Navigate(url)
		w.Run()

		captchaWinMu.Lock()
		if captchaWin == w {
			captchaWin = nil
		}
		captchaWinMu.Unlock()
	}()

	return gone
}

// newCaptchaWebView creates the WebView2 window; nil when the runtime is not
// installed or the environment could not be created. A panic inside the COM
// wrappers is turned into nil so the caller can fall back.
func newCaptchaWebView() (w webview2.WebView) {
	defer func() {
		if recover() != nil {
			w = nil
		}
	}()
	return webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath: filepath.Join(os.TempDir(), "xehn-proton-captcha-wv2"),
		WindowOptions: webview2.WindowOptions{
			Title:  "XEHN · Proton VPN 人机验证",
			Width:  560,
			Height: 760,
			Center: true,
		},
		AutoFocus: true,
	})
}

// closeProtonCaptchaWindow closes the in-app verification window, if one is
// open. Safe from any goroutine; a page opened in the system browser is left
// alone.
func closeProtonCaptchaWindow() {
	captchaWinMu.Lock()
	w := captchaWin
	captchaWin = nil
	captchaWinMu.Unlock()
	if w != nil {
		w.Destroy()
	}
}
