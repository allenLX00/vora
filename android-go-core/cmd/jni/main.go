package main

/*
#cgo LDFLAGS: -llog
#include <stdlib.h>

extern int vora_jni_protect_fd(int fd);
*/
import "C"

import (
	voracore "github.com/allenLX00/vora/android-go-core"
)

type jniProtector struct{}

func (jniProtector) Protect(fd int) bool {
	return C.vora_jni_protect_fd(C.int(fd)) != 0
}

//export vora_go_start_tunnel
func vora_go_start_tunnel(tunFd C.int, cfgC *C.char, dirC *C.char) *C.char {
	res := voracore.StartTunnel(int(tunFd), C.GoString(cfgC), C.GoString(dirC), jniProtector{})
	return C.CString(res)
}

//export vora_go_stop_tunnel
func vora_go_stop_tunnel() {
	voracore.StopTunnel()
}

//export vora_go_get_status_json
func vora_go_get_status_json() *C.char {
	return C.CString(voracore.GetStatusJSON())
}

//export vora_go_scan_warp_endpoints
func vora_go_scan_warp_endpoints(dirC *C.char, maxCandidates C.int) *C.char {
	res := voracore.ScanWarpEndpoints(C.GoString(dirC), jniProtector{}, int(maxCandidates))
	return C.CString(res)
}

//export vora_go_attach_psiphon_tun
func vora_go_attach_psiphon_tun(tunFd C.int, mtu C.int, psiphonPort C.int) *C.char {
	return C.CString(voracore.AttachPsiphonTun(int(tunFd), int(mtu), int(psiphonPort)))
}

func main() {}
