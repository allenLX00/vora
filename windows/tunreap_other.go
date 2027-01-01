//go:build !windows

package main

func reapOwnTunAdapters(func(string)) {}

func reapStaleWintun() {}
