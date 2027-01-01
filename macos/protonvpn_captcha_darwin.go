//go:build darwin

package main

func init() {
	// macOS has no in-process WebView2; hand the local Captcha bridge page to
	// the default browser. A nil channel means the driver cannot observe the
	// tab and simply waits for the bridge callback or timeout.
	protonCaptchaOpener = func(url string) <-chan struct{} {
		openURL(url)
		return nil
	}
}
