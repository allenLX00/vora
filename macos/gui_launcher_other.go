//go:build !windows && !darwin

package main

import "fmt"

func openWebUIWindow(u string) {
	fmt.Printf("XEHN Web UI: %s\n", u)
}
