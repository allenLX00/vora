//go:build !windows

package main

import "embed"

//go:embed all:webui
var webUIFS embed.FS
