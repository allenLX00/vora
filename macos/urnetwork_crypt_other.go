//go:build !windows && !darwin

package main

import (
	"encoding/base64"
	"strings"
)

func urNetProtect(plain string) (string, error) {
	return "plain:" + base64.StdEncoding.EncodeToString([]byte(plain)), nil
}

func urNetUnprotect(enc string) (string, error) {
	rawEnc := strings.TrimSpace(enc)
	rawEnc = strings.TrimPrefix(rawEnc, "plain:")
	b, err := base64.StdEncoding.DecodeString(rawEnc)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
