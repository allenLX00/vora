package voracore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/curve25519"
)

const (
	warpRegEndpoint   = "https://api.cloudflareclient.com/v0a2158/reg"
	warpPeerPublicKey = "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo="
	warpAccountFile   = "vora_warp_wg_account.json"
)

// WarpAccount holds the persisted Cloudflare WARP WireGuard credentials.
type WarpAccount struct {
	PrivateKey string    `json:"private_key"`
	PublicKey  string    `json:"public_key"`
	PeerPubKey string    `json:"peer_public_key"`
	ClientID   string    `json:"client_id"`
	Reserved   [3]byte   `json:"reserved"`
	V4         string    `json:"v4"`
	V6         string    `json:"v6"`
	CreatedAt  time.Time `json:"created_at"`
}

func loadOrRegisterWarpAccount(ctx context.Context, configDir string, protector SocketProtector) (*WarpAccount, error) {
	path := filepath.Join(configDir, warpAccountFile)
	if raw, err := os.ReadFile(path); err == nil {
		var acc WarpAccount
		if json.Unmarshal(raw, &acc) == nil && acc.PrivateKey != "" && acc.V4 != "" {
			if acc.PeerPubKey == "" {
				acc.PeerPubKey = warpPeerPublicKey
			}
			return &acc, nil
		}
	}

	var priv [32]byte
	if _, err := rand.Read(priv[:]); err != nil {
		return nil, fmt.Errorf("generate wg key: %w", err)
	}
	priv[0] &= 248
	priv[31] &= 127
	priv[31] |= 64
	pub, err := curve25519.X25519(priv[:], curve25519.Basepoint)
	if err != nil {
		return nil, fmt.Errorf("derive wg pubkey: %w", err)
	}

	privB64 := base64.StdEncoding.EncodeToString(priv[:])
	pubB64 := base64.StdEncoding.EncodeToString(pub)

	payload, _ := json.Marshal(map[string]any{
		"key":        pubB64,
		"install_id": "",
		"fcm_token":  "",
		"tos":        time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"model":      "Android",
		"type":       "Android",
		"locale":     "en_US",
	})

	dialer := protectedDialer(protector)
	// Try normal DNS first, then fall back to direct Cloudflare API IPs in case
	// ISP DNS poisons api.cloudflareclient.com.
	dialAddrs := []string{"", "162.159.192.1:443", "162.159.195.1:443"}
	var resp *http.Response
	var lastErr error
	for _, overrideAddr := range dialAddrs {
		override := overrideAddr
		client := &http.Client{
			Timeout: 8 * time.Second,
			Transport: &http.Transport{
				DialContext: func(c context.Context, network, addr string) (net.Conn, error) {
					if override != "" {
						return dialer.DialContext(c, "tcp4", override)
					}
					return dialer.DialContext(c, network, addr)
				},
				TLSClientConfig: &tls.Config{ServerName: "api.cloudflareclient.com"},
			},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, warpRegEndpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "okhttp/3.12.1")
		req.Header.Set("CF-Client-Version", "a-6.11-2223")
		r, err := client.Do(req)
		if err == nil && r.StatusCode >= 200 && r.StatusCode < 300 {
			resp = r
			break
		}
		if r != nil {
			lastErr = fmt.Errorf("warp register HTTP %d", r.StatusCode)
			_ = r.Body.Close()
		} else {
			lastErr = err
		}
	}
	if resp == nil {
		return nil, fmt.Errorf("warp register request: %w", lastErr)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return nil, err
	}

	var regResp struct {
		Config struct {
			ClientID  string `json:"client_id"`
			Interface struct {
				Addresses struct {
					V4 string `json:"v4"`
					V6 string `json:"v6"`
				} `json:"addresses"`
			} `json:"interface"`
			Peers []struct {
				PublicKey string `json:"public_key"`
			} `json:"peers"`
		} `json:"config"`
	}
	if err := json.Unmarshal(body, &regResp); err != nil {
		return nil, fmt.Errorf("warp register parse: %w", err)
	}
	if regResp.Config.Interface.Addresses.V4 == "" {
		return nil, fmt.Errorf("warp register missing v4 address")
	}

	var reserved [3]byte
	if dec, err := base64.StdEncoding.DecodeString(regResp.Config.ClientID); err == nil && len(dec) >= 3 {
		copy(reserved[:], dec[:3])
	}
	peerPub := warpPeerPublicKey
	if len(regResp.Config.Peers) > 0 && regResp.Config.Peers[0].PublicKey != "" {
		peerPub = regResp.Config.Peers[0].PublicKey
	}

	acc := &WarpAccount{
		PrivateKey: privB64,
		PublicKey:  pubB64,
		PeerPubKey: peerPub,
		ClientID:   regResp.Config.ClientID,
		Reserved:   reserved,
		V4:         regResp.Config.Interface.Addresses.V4,
		V6:         regResp.Config.Interface.Addresses.V6,
		CreatedAt:  time.Now().UTC(),
	}
	_ = os.MkdirAll(configDir, 0o700)
	if out, err := json.MarshalIndent(acc, "", "  "); err == nil {
		_ = os.WriteFile(path, out, 0o600)
	}
	return acc, nil
}
