//go:build !windows

package core

func RemoveWintunDevice(string) error { return nil }

func WintunAdapters() ([]WintunDevice, error) { return nil, nil }

func CleanStaleWintun(bool) ([]WintunDevice, []error) { return nil, nil }
