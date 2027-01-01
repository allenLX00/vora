//go:build !windows && !darwin

package main

func dnsGuardPath() string { return "" }

func guardHostDNS(options, func(string)) {}

func restoreHostDNS() {}
