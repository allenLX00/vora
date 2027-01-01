//go:build windows

package main

func init() {
	protonCaptchaOpener = openProtonCaptchaWindow
	protonCaptchaCloser = closeProtonCaptchaWindow
}
