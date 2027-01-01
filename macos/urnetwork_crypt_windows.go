//go:build windows

package main

import (
	"encoding/base64"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func urNetProtect(plain string) (string, error) {
	raw := []byte(plain)
	if len(raw) == 0 {
		return "", fmt.Errorf("empty secret")
	}
	inBlob := windows.DataBlob{
		Size: uint32(len(raw)),
		Data: &raw[0],
	}
	var outBlob windows.DataBlob
	if err := windows.CryptProtectData(&inBlob, nil, nil, 0, nil, 0, &outBlob); err != nil {
		return "", err
	}
	if outBlob.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	}
	if outBlob.Size == 0 || outBlob.Data == nil {
		return "", fmt.Errorf("CryptProtectData returned empty output")
	}
	buf := make([]byte, int(outBlob.Size))
	copy(buf, unsafe.Slice(outBlob.Data, int(outBlob.Size)))
	return base64.StdEncoding.EncodeToString(buf), nil
}

func urNetUnprotect(enc string) (string, error) {
	enc = strings.TrimSpace(enc)
	if enc == "" {
		return "", fmt.Errorf("empty protected secret")
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 {
		return "", fmt.Errorf("empty decoded secret")
	}
	inBlob := windows.DataBlob{
		Size: uint32(len(raw)),
		Data: &raw[0],
	}
	var outBlob windows.DataBlob
	if err := windows.CryptUnprotectData(&inBlob, nil, nil, 0, nil, 0, &outBlob); err != nil {
		return "", err
	}
	if outBlob.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(outBlob.Data)))
	}
	if outBlob.Size == 0 || outBlob.Data == nil {
		return "", nil
	}
	buf := make([]byte, int(outBlob.Size))
	copy(buf, unsafe.Slice(outBlob.Data, int(outBlob.Size)))
	return string(buf), nil
}
