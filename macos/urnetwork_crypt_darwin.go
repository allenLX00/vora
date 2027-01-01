//go:build darwin

package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	urNetKeychainService = "io.xehn.client"
	urNetKeychainAccount = "urnet-seal-key"
	urNetGCMPrefix       = "kcgcm:"
)

func urNetMacKey() ([]byte, error) {
	if out, err := exec.Command("/usr/bin/security", "find-generic-password",
		"-s", urNetKeychainService, "-a", urNetKeychainAccount, "-w").Output(); err == nil {
		hexStr := strings.TrimSpace(string(out))
		if b, derr := hex.DecodeString(hexStr); derr == nil && len(b) == 32 {
			return b, nil
		}
	}

	// Attempt to provision a random 32-byte key in the user's login Keychain.
	var key [32]byte
	if _, err := rand.Read(key[:]); err == nil {
		hexKey := hex.EncodeToString(key[:])
		if err := exec.Command("/usr/bin/security", "add-generic-password",
			"-U", "-A", "-s", urNetKeychainService, "-a", urNetKeychainAccount, "-w", hexKey).Run(); err == nil {
			return key[:], nil
		}
	}

	// Fallback if Keychain is locked or unavailable (e.g., headless SSH / root).
	dir, err := appDir()
	if err == nil {
		kf := filepath.Join(dir, ".urnet-seal.key")
		if raw, rerr := os.ReadFile(kf); rerr == nil {
			if b, derr := hex.DecodeString(strings.TrimSpace(string(raw))); derr == nil && len(b) == 32 {
				return b, nil
			}
		}
		var fk [32]byte
		if _, rerr := rand.Read(fk[:]); rerr == nil {
			if werr := os.WriteFile(kf, []byte(hex.EncodeToString(fk[:])), 0o600); werr == nil {
				return fk[:], nil
			}
		}
	}

	seed := machineSeed()
	if seed == "" {
		seed = "xehn-macos-urnet-fallback"
	}
	sum := sha256.Sum256([]byte("xehn-urnet-v1|" + seed))
	return sum[:], nil
}

func urNetProtect(plain string) (string, error) {
	if plain == "" {
		return "", fmt.Errorf("empty secret")
	}
	key, err := urNetMacKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return urNetGCMPrefix + base64.StdEncoding.EncodeToString(ct), nil
}

func urNetUnprotect(enc string) (string, error) {
	rawEnc := strings.TrimSpace(enc)
	if rawEnc == "" {
		return "", fmt.Errorf("empty protected secret")
	}
	if strings.HasPrefix(rawEnc, "plain:") {
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(rawEnc, "plain:"))
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	if strings.HasPrefix(rawEnc, urNetGCMPrefix) {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(rawEnc, urNetGCMPrefix))
		if err != nil {
			return "", err
		}
		key, err := urNetMacKey()
		if err != nil {
			return "", err
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return "", err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return "", err
		}
		if len(raw) < gcm.NonceSize() {
			return "", fmt.Errorf("corrupt sealed secret")
		}
		nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
		plain, err := gcm.Open(nil, nonce, ct, nil)
		if err != nil {
			return "", err
		}
		return string(plain), nil
	}
	b, err := base64.StdEncoding.DecodeString(rawEnc)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
