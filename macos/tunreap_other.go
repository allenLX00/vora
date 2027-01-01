//go:build !windows && !darwin

package main

func reapOwnTunAdapters(func(string)) {}

func reapStaleWintun() {}
