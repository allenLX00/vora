//go:build !windows

package main

func dnsGuardPath() string { return "" }

func guardHostDNS(options, func(string)) {}

func restoreHostDNS() {}
