package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	srp "github.com/ProtonMail/go-srp"
)

// Verified Proton AG API edge IPs (AS62371 / AS209103) used as fallback
// when local ISP DNS poisons vpn-api.proton.me (e.g. to 31.13.76.65).
var protonAPIFallbackIPs = []string{
	"185.159.159.148",
	"185.159.159.149",
	"185.159.159.150",
	"185.159.159.151",
}

const (
	protonAPIBase     = "https://vpn-api.proton.me"
	protonAppVersion  = "android-vpn@5.20.74.0+apk"
	protonUserAgent   = "ProtonVPN/5.20.74.0 (Android 15; google Pixel 8)"
	protonAccountFile = "proton_account.json"
	protonServersFile = "proton_servers.json"
	protonServerCache = 6 * time.Hour
)

var (
	errProtonNeed2FA        = errors.New("proton: 需要 6 位身份验证器动态码 (TOTP 2FA)")
	errProtonHumanVerify    = errors.New("proton: 需要完成 Proton Captcha 人机验证（代码 9001）")
	errProtonUnauthorized   = errors.New("proton: 会话已过期或未授权 (HTTP 401)")
)

// protonWGConfig holds the WireGuard parameters required to build a mihomo
// wireguard outbound chained behind WARP or a subscription node.
type protonWGConfig struct {
	ServerName   string `json:"serverName,omitempty"`
	Country      string `json:"country,omitempty"`
	City         string `json:"city,omitempty"`
	EntryIP      string `json:"entryIp"`
	Port         int    `json:"port"`
	PublicKey    string `json:"publicKey"`
	PrivateKey   string `json:"privateKey"`
	ClientIP     string `json:"clientIp,omitempty"`
	Domain       string `json:"domain,omitempty"`
	StaticConfig bool   `json:"staticConfig,omitempty"` // true for imported .conf (no local-agent needed)
}

type protonServer struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ExitCountry string  `json:"exitCountry"`
	City        string  `json:"city,omitempty"`
	Tier        int     `json:"tier"`
	Load        int     `json:"load"`
	Score       float64 `json:"score"`
	Status      int     `json:"status"`
	EntryIP     string  `json:"entryIp"`
	PublicKey   string  `json:"publicKey"`
	Domain      string  `json:"domain"`
	Port        int     `json:"port"`
}

type protonAccount struct {
	Mode          string          `json:"mode"` // "account" or "wgconf"
	IsGuest       bool            `json:"isGuest,omitempty"`
	Username      string          `json:"username"`
	UserID        string          `json:"userId,omitempty"`
	UID           string          `json:"uid,omitempty"`
	AccessToken   string          `json:"accessToken,omitempty"`
	RefreshToken  string          `json:"refreshToken,omitempty"`
	MaxTier       int             `json:"maxTier"`
	Ed25519Seed   string          `json:"ed25519Seed,omitempty"`   // base64 32-byte seed
	WGPrivateKey  string          `json:"wgPrivateKey,omitempty"`  // base64 32-byte X25519 private key
	ClientPubPEM  string          `json:"clientPubPem,omitempty"`  // Ed25519 SPKI PEM
	CertPEM       string          `json:"certPem,omitempty"`       // Proton client certificate PEM
	CertExpiry    int64           `json:"certExpiry,omitempty"`    // Unix seconds
	CertRefreshAt int64           `json:"certRefreshAt,omitempty"` // Unix seconds
	ImportedWG    *protonWGConfig `json:"importedWg,omitempty"`
	UpdatedAt     time.Time       `json:"updatedAt"`
}

type protonServersCache struct {
	UpdatedAt time.Time      `json:"updatedAt"`
	Servers   []protonServer `json:"servers"`
}

func protonAccountPath() string {
	d, err := appDir()
	if err != nil {
		return protonAccountFile
	}
	return filepath.Join(d, protonAccountFile)
}

func protonServersPath() string {
	d, err := appDir()
	if err != nil {
		return protonServersFile
	}
	return filepath.Join(d, protonServersFile)
}

func loadProtonAccount() (*protonAccount, error) {
	raw, err := os.ReadFile(protonAccountPath())
	if err != nil {
		return nil, err
	}
	var acct protonAccount
	if err := json.Unmarshal(raw, &acct); err != nil {
		return nil, err
	}
	if acct.Mode == "" {
		if acct.ImportedWG != nil {
			acct.Mode = "wgconf"
		} else {
			acct.Mode = "account"
		}
	}
	return &acct, nil
}

func saveProtonAccount(acct *protonAccount) error {
	if acct == nil {
		return errors.New("proton: empty account")
	}
	acct.UpdatedAt = time.Now().UTC()
	if err := os.MkdirAll(filepath.Dir(protonAccountPath()), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(acct, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(protonAccountPath(), raw, 0o600)
}

func clearProtonAccount() error {
	err1 := os.Remove(protonAccountPath())
	err2 := os.Remove(protonServersPath())
	if err1 != nil && !os.IsNotExist(err1) {
		return err1
	}
	if err2 != nil && !os.IsNotExist(err2) {
		return err2
	}
	return nil
}

func loadProtonServersCache() ([]protonServer, time.Time) {
	raw, err := os.ReadFile(protonServersPath())
	if err != nil {
		return nil, time.Time{}
	}
	var c protonServersCache
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, time.Time{}
	}
	return c.Servers, c.UpdatedAt
}

func saveProtonServersCache(servers []protonServer) {
	_ = os.MkdirAll(filepath.Dir(protonAccountPath()), 0o755)
	raw, err := json.Marshal(protonServersCache{
		UpdatedAt: time.Now().UTC(),
		Servers:   servers,
	})
	if err != nil {
		return
	}
	_ = os.WriteFile(protonServersPath(), raw, 0o600)
}

// generateProtonKeyMaterial creates a fresh Ed25519 keypair, derives its
// RFC 7748 X25519 WireGuard private key, and encodes the Ed25519 SPKI PEM.
func generateProtonKeyMaterial() (seedB64, wgPrivB64, spkiPEM string, err error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err = rand.Read(seed); err != nil {
		return "", "", "", err
	}
	return deriveProtonKeysFromSeed(seed)
}

func deriveProtonKeysFromSeed(seed []byte) (seedB64, wgPrivB64, spkiPEM string, err error) {
	if len(seed) != ed25519.SeedSize {
		return "", "", "", fmt.Errorf("proton: invalid Ed25519 seed length %d", len(seed))
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", "", "", err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})

	// RFC 7748 / libsodium crypto_sign_ed25519_sk_to_curve25519:
	// SHA-512(seed)[0:32] with Curve25519 clamping.
	h := sha512.Sum512(seed)
	var x25519Priv [32]byte
	copy(x25519Priv[:], h[:32])
	x25519Priv[0] &= 248
	x25519Priv[31] &= 127
	x25519Priv[31] |= 64

	return base64.StdEncoding.EncodeToString(seed),
		base64.StdEncoding.EncodeToString(x25519Priv[:]),
		string(pemBytes),
		nil
}

func protonEd25519PrivateKey(acct *protonAccount) (ed25519.PrivateKey, error) {
	if acct == nil || acct.Ed25519Seed == "" {
		return nil, errors.New("proton: 缺少本地 Ed25519 密钥")
	}
	seed, err := base64.StdEncoding.DecodeString(acct.Ed25519Seed)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("proton: 本地 Ed25519 密钥损坏")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

type protonAPIClient struct {
	httpClient   *http.Client
	baseURL      string
	uid          string
	accessToken  string
	refreshToken string
	hvToken      string
	hvType       string
}

func newProtonAPIClient(uid, accessToken, refreshToken, proxyAddr string, timeout time.Duration) *protonAPIClient {
	if timeout <= 0 {
		timeout = 25 * time.Second
	}
	dialer := &net.Dialer{
		Timeout:   8 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	if strings.TrimSpace(proxyAddr) != "" {
		p := strings.TrimSpace(proxyAddr)
		if !strings.Contains(p, "://") {
			p = "http://" + p
		}
		if u, err := url.Parse(p); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	} else {
		// Direct mode: bypass poisoned ISP DNS via DoH + verified Proton AG IPs
		// and split the TLS ClientHello to evade SNI-based resets.
		tr.TLSClientConfig = &tls.Config{
			ServerName: "vpn-api.proton.me",
			MinVersion: tls.VersionTLS12,
		}
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil || port == "" {
				return dialer.DialContext(ctx, network, addr)
			}
			if ip := net.ParseIP(host); (ip != nil && ip.IsLoopback()) || strings.EqualFold(host, "localhost") {
				return dialer.DialContext(ctx, network, addr)
			}
			var static []string
			if strings.EqualFold(host, "vpn-api.proton.me") {
				static = protonAPIFallbackIPs
			}
			// Prefer DoH results first, then verified static pool.
			var cands []string
			seen := make(map[string]struct{})
			for _, ip := range dohLookupIPv4(ctx, host) {
				if _, ok := seen[ip]; !ok {
					seen[ip] = struct{}{}
					cands = append(cands, ip)
				}
			}
			for _, ip := range static {
				if _, ok := seen[ip]; !ok {
					seen[ip] = struct{}{}
					cands = append(cands, ip)
				}
			}
			var lastErr error
			for _, ip := range cands {
				dCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				c, derr := dialer.DialContext(dCtx, "tcp4", net.JoinHostPort(ip, port))
				cancel()
				if derr == nil {
					return newTLSFragConn(c), nil
				}
				lastErr = derr
			}
			c, serr := dialer.DialContext(ctx, network, addr)
			if serr == nil {
				return newTLSFragConn(c), nil
			}
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, serr
		}
	}
	// Keep the session cookies that accompany the verification flow (the
	// captcha page sets Session-Id): the widget's /validate and /finalize
	// calls are answered through this same client and are bound to them.
	jar, _ := cookiejar.New(nil)
	return &protonAPIClient{
		httpClient:   &http.Client{Transport: tr, Timeout: timeout, Jar: jar},
		baseURL:      protonAPIBase,
		uid:          uid,
		accessToken:  accessToken,
		refreshToken: refreshToken,
	}
}

type protonAPIResponse struct {
	Code    int    `json:"Code"`
	Error   string `json:"Error"`
	Details struct {
		HumanVerificationMethods []string `json:"HumanVerificationMethods"`
		HumanVerificationToken   string   `json:"HumanVerificationToken"`
		WebUrl                   string   `json:"WebUrl"`
	} `json:"Details"`
}

func (c *protonAPIClient) doJSON(ctx context.Context, method, path string, body any, out any) (int, []byte, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	apiBase := c.baseURL
	if apiBase == "" {
		apiBase = protonAPIBase
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(apiBase, "/")+path, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/vnd.protonmail.v1+json")
	req.Header.Set("x-pm-appversion", protonAppVersion)
	req.Header.Set("User-Agent", protonUserAgent)
	req.Header.Set("x-pm-locale", "en_US")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.uid != "" {
		req.Header.Set("x-pm-uid", c.uid)
	}
	if c.accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.accessToken)
	}
	if c.hvToken != "" {
		hvType := c.hvType
		if hvType == "" {
			hvType = "captcha"
		}
		req.Header.Set("x-pm-human-verification-token", c.hvToken)
		req.Header.Set("x-pm-human-verification-token-type", hvType)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return resp.StatusCode, raw, errProtonUnauthorized
	}
	var base protonAPIResponse
	_ = json.Unmarshal(raw, &base)
	if base.Code == 9001 {
		hvErr := &protonHumanVerifyError{
			Token:   strings.TrimSpace(base.Details.HumanVerificationToken),
			Methods: base.Details.HumanVerificationMethods,
			WebURL:  strings.TrimSpace(base.Details.WebUrl),
			Message: strings.TrimSpace(base.Error),
		}
		if hvErr.Token != "" && c.hvToken == "" && protonCaptchaOpener != nil {
			solved, serr := solveProtonCaptchaInBrowser(ctx, c, hvErr, protonCaptchaOpener)
			if serr != nil {
				return resp.StatusCode, raw, fmt.Errorf("%w: %v", errProtonHumanVerify, serr)
			}
			c.hvToken = solved
			c.hvType = "captcha"
			return c.doJSON(ctx, method, path, body, out)
		}
		return resp.StatusCode, raw, hvErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || (base.Code != 0 && base.Code != 1000) {
		msg := strings.TrimSpace(base.Error)
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d (Code %d)", resp.StatusCode, base.Code)
		} else if base.Code != 0 {
			msg = fmt.Sprintf("%s (Code %d)", msg, base.Code)
		}
		return resp.StatusCode, raw, fmt.Errorf("Proton API 错误: %s", msg)
	}
	c.hvToken = ""
	c.hvType = ""
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, raw, fmt.Errorf("解析 Proton 响应失败: %w", err)
		}
	}
	return resp.StatusCode, raw, nil
}

func protonDevicePayload(forLogin bool) map[string]any {
	dev := map[string]any{
		"v":                    "2.0.7",
		"appLang":              "en",
		"timezone":             "UTC",
		"deviceName":           protonDeviceHash("Pixel 8/google shiba"),
		"regionCode":           "US",
		"timezoneOffset":       0,
		"isJailbreak":          false,
		"preferredContentSize": "1.0",
		"storageCapacity":      128.0,
		"isDarkmodeOn":         false,
		"keyboards":            []string{},
	}
	if forLogin {
		dev["type"] = "me.proton.core.challenge.data.frame.ChallengeFrame.Device"
	}
	return map[string]any{
		"Payload": map[string]any{
			"vpn-android-v4-challenge-0": dev,
		},
	}
}

func protonDeviceHash(desc string) int64 {
	var weight int64 = 1
	var device int64
	for i := 0; i < len(desc); i++ {
		device += int64(int8(desc[i])) * weight
		weight = (weight * 7) % 100000007
	}
	return device
}

func (c *protonAPIClient) createUnauthSession(ctx context.Context) error {
	var resp struct {
		UID          string `json:"UID"`
		AccessToken  string `json:"AccessToken"`
		RefreshToken string `json:"RefreshToken"`
	}
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/auth/v4/sessions", protonDevicePayload(false), &resp); err != nil {
		return err
	}
	c.uid = resp.UID
	c.accessToken = resp.AccessToken
	c.refreshToken = resp.RefreshToken
	return nil
}

func (c *protonAPIClient) refreshSession(ctx context.Context) error {
	if c.uid == "" || c.refreshToken == "" {
		return errProtonUnauthorized
	}
	body := map[string]any{
		"UID":          c.uid,
		"RefreshToken": c.refreshToken,
		"ResponseType": "token",
		"GrantType":    "refresh_token",
		"RedirectURI":  "http://protonmail.ch",
	}
	var resp struct {
		UID          string `json:"UID"`
		AccessToken  string `json:"AccessToken"`
		RefreshToken string `json:"RefreshToken"`
	}
	if _, _, err := c.doJSON(ctx, http.MethodPost, "/auth/v4/refresh", body, &resp); err != nil {
		return err
	}
	if resp.UID != "" {
		c.uid = resp.UID
	}
	if resp.AccessToken != "" {
		c.accessToken = resp.AccessToken
	}
	if resp.RefreshToken != "" {
		c.refreshToken = resp.RefreshToken
	}
	return nil
}

func loginProton(ctx context.Context, username, password, totpCode, proxyAddr string) (*protonAccount, []protonServer, error) {
	username = strings.TrimSpace(username)
	totpCode = strings.TrimSpace(totpCode)
	if username == "" || password == "" {
		return nil, nil, errors.New("请输入 Proton 用户名和密码")
	}
	if len([]byte(password)) > 72 {
		return nil, nil, errors.New("Proton SRP v4 密码长度不能超过 72 字节")
	}

	api := newProtonAPIClient("", "", "", proxyAddr, 30*time.Second)
	// Best-effort unauth session context (matches Proton Core Android flow).
	_ = api.createUnauthSession(ctx)

	// 1. Fetch SRP parameters
	var info struct {
		Version         int    `json:"Version"`
		Modulus         string `json:"Modulus"`
		ServerEphemeral string `json:"ServerEphemeral"`
		Salt            string `json:"Salt"`
		SRPSession      string `json:"SRPSession"`
	}
	_, _, err := api.doJSON(ctx, http.MethodPost, "/auth/v4/info", map[string]any{
		"Username": username,
		"Intent":   "Proton",
	}, &info)
	if errors.Is(err, errProtonUnauthorized) {
		if serr := api.createUnauthSession(ctx); serr != nil {
			return nil, nil, serr
		}
		_, _, err = api.doJSON(ctx, http.MethodPost, "/auth/v4/info", map[string]any{
			"Username": username,
			"Intent":   "Proton",
		}, &info)
	}
	if err != nil {
		return nil, nil, err
	}
	if info.Version != 4 {
		return nil, nil, fmt.Errorf("不支持的 Proton SRP 版本: %d", info.Version)
	}

	// 2. Compute SRP v4 proofs via official ProtonMail/go-srp
	auth, err := srp.NewAuth(info.Version, username, []byte(password), info.Salt, info.Modulus, info.ServerEphemeral)
	if err != nil {
		return nil, nil, fmt.Errorf("SRP 参数校验失败: %w", err)
	}
	proofs, err := auth.GenerateProofs(2048)
	if err != nil {
		return nil, nil, fmt.Errorf("SRP 证明计算失败: %w", err)
	}

	// 3. Submit login proofs
	loginBody := protonDevicePayload(true)
	loginBody["Username"] = username
	loginBody["ClientEphemeral"] = base64.StdEncoding.EncodeToString(proofs.ClientEphemeral)
	loginBody["ClientProof"] = base64.StdEncoding.EncodeToString(proofs.ClientProof)
	loginBody["SRPSession"] = info.SRPSession

	var loginResp struct {
		UID          string `json:"UID"`
		AccessToken  string `json:"AccessToken"`
		RefreshToken string `json:"RefreshToken"`
		UserID       string `json:"UserID"`
		ServerProof  string `json:"ServerProof"`
		TwoFactor    struct {
			Enabled int `json:"Enabled"`
		} `json:"2FA"`
	}
	if _, _, err := api.doJSON(ctx, http.MethodPost, "/auth/v4", loginBody, &loginResp); err != nil {
		return nil, nil, err
	}
	wantProof := base64.StdEncoding.EncodeToString(proofs.ExpectedServerProof)
	if loginResp.ServerProof != wantProof {
		return nil, nil, errors.New("Proton 服务端 SRP 证明校验失败")
	}

	api.uid = loginResp.UID
	api.accessToken = loginResp.AccessToken
	api.refreshToken = loginResp.RefreshToken

	// 4. Optional TOTP 2FA
	if loginResp.TwoFactor.Enabled != 0 {
		if loginResp.TwoFactor.Enabled&1 == 0 {
			_, _, _ = api.doJSON(ctx, http.MethodDelete, "/auth/v4", nil, nil)
			return nil, nil, errors.New("此账号启用了不支持的二次验证方式（仅支持 6 位 TOTP 验证码）")
		}
		if totpCode == "" {
			_, _, _ = api.doJSON(ctx, http.MethodDelete, "/auth/v4", nil, nil)
			return nil, nil, errProtonNeed2FA
		}
		if _, _, err := api.doJSON(ctx, http.MethodPost, "/auth/v4/2fa", map[string]any{
			"TwoFactorCode": totpCode,
		}, nil); err != nil {
			_, _, _ = api.doJSON(ctx, http.MethodDelete, "/auth/v4", nil, nil)
			return nil, nil, fmt.Errorf("2FA 验证失败: %w", err)
		}
	}

	// 5. Generate local Ed25519 / X25519 keypair
	seedB64, wgPrivB64, spkiPEM, err := generateProtonKeyMaterial()
	if err != nil {
		return nil, nil, err
	}

	// 6. Query VPN tier and eligible WireGuard UDP logical servers
	maxTier := api.fetchMaxTier(ctx)
	servers, err := api.fetchLogicalServers(ctx, maxTier)
	if err != nil {
		return nil, nil, fmt.Errorf("获取 Proton 节点列表失败: %w", err)
	}

	acct := &protonAccount{
		Mode:         "account",
		Username:     username,
		UserID:       loginResp.UserID,
		UID:          api.uid,
		AccessToken:  api.accessToken,
		RefreshToken: api.refreshToken,
		MaxTier:      maxTier,
		Ed25519Seed:  seedB64,
		WGPrivateKey: wgPrivB64,
		ClientPubPEM: spkiPEM,
	}
	if err := saveProtonAccount(acct); err != nil {
		return nil, nil, err
	}
	saveProtonServersCache(servers)
	return acct, servers, nil
}


// loginProtonGuest registers a free credentialless guest Proton VPN session
// following the Android client flow (POST /auth/v4/sessions ->
// POST /auth/v4/credentialless -> GET /auth/v4/scopes -> GET /vpn/v2/logicals).
func loginProtonGuest(ctx context.Context, proxyAddr string) (*protonAccount, []protonServer, error) {
	return loginProtonGuestWithBase(ctx, protonAPIBase, proxyAddr)
}

func loginProtonGuestWithBase(ctx context.Context, baseURL, proxyAddr string) (*protonAccount, []protonServer, error) {
	api := newProtonAPIClient("", "", "", proxyAddr, 30*time.Second)
	if strings.TrimSpace(baseURL) != "" {
		api.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	}

	if err := api.createUnauthSession(ctx); err != nil {
		return nil, nil, fmt.Errorf("创建 Proton 匿名会话失败: %w", err)
	}

	var guestResp struct {
		UserID       string   `json:"UserID"`
		UID          string   `json:"UID"`
		AccessToken  string   `json:"AccessToken"`
		RefreshToken string   `json:"RefreshToken"`
		Scopes       []string `json:"Scopes"`
	}
	if _, _, err := api.doJSON(ctx, http.MethodPost, "/auth/v4/credentialless", protonDevicePayload(true), &guestResp); err != nil {
		return nil, nil, fmt.Errorf("注册 Proton 免费游客账号失败: %w", err)
	}
	if guestResp.UID != "" {
		api.uid = guestResp.UID
	}
	if guestResp.AccessToken != "" {
		api.accessToken = guestResp.AccessToken
	}
	if guestResp.RefreshToken != "" {
		api.refreshToken = guestResp.RefreshToken
	}
	if api.uid == "" || api.accessToken == "" {
		return nil, nil, errors.New("Proton 免费游客会话返回不完整（缺少 UID 或 AccessToken）")
	}

	// Confirm session scopes (matches Proton Android / usque-app guest workflow).
	var scopesResp struct {
		Scopes []string `json:"Scopes"`
	}
	_, _, _ = api.doJSON(ctx, http.MethodGet, "/auth/v4/scopes", nil, &scopesResp)

	seedB64, wgPrivB64, spkiPEM, err := generateProtonKeyMaterial()
	if err != nil {
		return nil, nil, err
	}

	// Best-effort client certificate issuance right away so connecting is faster.
	certPEM, certExp, certRef, _ := api.issueCertificate(ctx, spkiPEM)

	servers, err := api.fetchLogicalServers(ctx, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("获取 Proton 免费节点列表失败: %w", err)
	}
	if len(servers) == 0 {
		return nil, nil, errors.New("未获取到可用的 Proton 免费 WireGuard 节点")
	}

	acct := &protonAccount{
		Mode:          "account",
		IsGuest:       true,
		Username:      "Free Guest",
		UserID:        guestResp.UserID,
		UID:           api.uid,
		AccessToken:   api.accessToken,
		RefreshToken:  api.refreshToken,
		MaxTier:       0,
		Ed25519Seed:   seedB64,
		WGPrivateKey:  wgPrivB64,
		ClientPubPEM:  spkiPEM,
		CertPEM:       certPEM,
		CertExpiry:    certExp,
		CertRefreshAt: certRef,
	}
	if err := saveProtonAccount(acct); err != nil {
		return nil, nil, err
	}
	saveProtonServersCache(servers)
	return acct, servers, nil
}

func (c *protonAPIClient) fetchMaxTier(ctx context.Context) int {
	var resp struct {
		VPN struct {
			MaxTier int `json:"MaxTier"`
		} `json:"VPN"`
	}
	if _, _, err := c.doJSON(ctx, http.MethodGet, "/vpn/v2", nil, &resp); err == nil {
		return resp.VPN.MaxTier
	}
	return 0
}

func (c *protonAPIClient) fetchLogicalServers(ctx context.Context, maxTier int) ([]protonServer, error) {
	type logicalResp struct {
		LogicalServers []struct {
			ID          string  `json:"ID"`
			Name        string  `json:"Name"`
			ExitCountry string  `json:"ExitCountry"`
			City        string  `json:"City"`
			Tier        int     `json:"Tier"`
			Load        int     `json:"Load"`
			Score       float64 `json:"Score"`
			Status      *int    `json:"Status"`
			Servers     []struct {
				EntryIP         string `json:"EntryIP"`
				Domain          string `json:"Domain"`
				X25519PublicKey string `json:"X25519PublicKey"`
				Status          *int   `json:"Status"`
				EntryIPs        map[string]struct {
					IPv4  string `json:"IPv4"`
					Ports []int  `json:"Ports"`
				} `json:"EntryPerProtocol"`
			} `json:"Servers"`
		} `json:"LogicalServers"`
	}
	// Prefer /vpn/v1/logicals (returns explicit Status, Load, and Score for free Tier=0 servers);
	// fall back to /vpn/v2/logicals where Status may be omitted (moved to StatusReference).
	var resp logicalResp
	var lastErr error
	paths := []string{
		"/vpn/v1/logicals",
		"/vpn/v2/logicals?WithEntriesForProtocols=WireGuardUDP&WithState=true",
	}
	for _, path := range paths {
		var tmp logicalResp
		if _, _, err := c.doJSON(ctx, http.MethodGet, path, nil, &tmp); err != nil {
			lastErr = err
			continue
		}
		if len(tmp.LogicalServers) > 0 {
			resp = tmp
			lastErr = nil
			break
		}
	}
	if len(resp.LogicalServers) == 0 && lastErr != nil {
		return nil, lastErr
	}
	out := make([]protonServer, 0, len(resp.LogicalServers))
	for _, ls := range resp.LogicalServers {
		lsStatus := 1
		if ls.Status != nil {
			lsStatus = *ls.Status
		}
		if lsStatus == 0 || ls.Tier > maxTier {
			continue
		}
		var chosenEntry, chosenPub, chosenDomain string
		chosenPort := 51820
		for _, srv := range ls.Servers {
			srvStatus := 1
			if srv.Status != nil {
				srvStatus = *srv.Status
			}
			if srvStatus == 0 || strings.TrimSpace(srv.X25519PublicKey) == "" {
				continue
			}
			ip := strings.TrimSpace(srv.EntryIP)
			port := 51820
			if ep, ok := srv.EntryIPs["WireGuardUDP"]; ok {
				if strings.TrimSpace(ep.IPv4) != "" {
					ip = strings.TrimSpace(ep.IPv4)
				}
				if len(ep.Ports) > 0 && ep.Ports[0] > 0 {
					port = ep.Ports[0]
				}
			}
			if ip == "" {
				continue
			}
			chosenEntry = ip
			chosenPub = strings.TrimSpace(srv.X25519PublicKey)
			chosenDomain = strings.TrimSpace(srv.Domain)
			chosenPort = port
			break
		}
		if chosenEntry == "" {
			continue
		}
		out = append(out, protonServer{
			ID:          ls.ID,
			Name:        ls.Name,
			ExitCountry: strings.ToUpper(strings.TrimSpace(ls.ExitCountry)),
			City:        strings.TrimSpace(ls.City),
			Tier:        ls.Tier,
			Load:        ls.Load,
			Score:       ls.Score,
			Status:      lsStatus,
			EntryIP:     chosenEntry,
			PublicKey:   chosenPub,
			Domain:      chosenDomain,
			Port:        chosenPort,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score < out[j].Score
		}
		if out[i].Load != out[j].Load {
			return out[i].Load < out[j].Load
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (c *protonAPIClient) issueCertificate(ctx context.Context, spkiPEM string) (certPEM string, expiry, refreshAt int64, err error) {
	body := map[string]any{
		"ClientPublicKey":     spkiPEM,
		"ClientPublicKeyMode": "EC",
		"DeviceName":          "XEHN",
		"Mode":                "session",
		"Features":            []string{},
	}
	var resp struct {
		Certificate    string `json:"Certificate"`
		ExpirationTime int64  `json:"ExpirationTime"`
		RefreshTime    int64  `json:"RefreshTime"`
	}
	if _, _, err = c.doJSON(ctx, http.MethodPost, "/vpn/v1/certificate", body, &resp); err != nil {
		return "", 0, 0, err
	}
	if !strings.Contains(resp.Certificate, "BEGIN CERTIFICATE") {
		return "", 0, 0, errors.New("Proton 证书响应无效")
	}
	return resp.Certificate, resp.ExpirationTime, resp.RefreshTime, nil
}

func ensureProtonCertificate(ctx context.Context, acct *protonAccount, proxyAddr string) error {
	if acct == nil || acct.Mode != "account" {
		return nil
	}
	now := time.Now().Unix()
	if acct.CertPEM != "" && acct.CertExpiry > now+300 && (acct.CertRefreshAt == 0 || acct.CertRefreshAt > now) {
		return nil
	}
	if acct.ClientPubPEM == "" || acct.Ed25519Seed == "" {
		seedB64, wgPrivB64, spkiPEM, err := generateProtonKeyMaterial()
		if err != nil {
			return err
		}
		acct.Ed25519Seed = seedB64
		acct.WGPrivateKey = wgPrivB64
		acct.ClientPubPEM = spkiPEM
	}
	api := newProtonAPIClient(acct.UID, acct.AccessToken, acct.RefreshToken, proxyAddr, 25*time.Second)
	cert, exp, ref, err := api.issueCertificate(ctx, acct.ClientPubPEM)
	if errors.Is(err, errProtonUnauthorized) {
		if rerr := api.refreshSession(ctx); rerr != nil {
			return fmt.Errorf("Proton 会话刷新失败，请重新登录: %w", rerr)
		}
		acct.UID = api.uid
		acct.AccessToken = api.accessToken
		acct.RefreshToken = api.refreshToken
		cert, exp, ref, err = api.issueCertificate(ctx, acct.ClientPubPEM)
	}
	if err != nil {
		return fmt.Errorf("签发 Proton 连接证书失败: %w", err)
	}
	acct.CertPEM = cert
	acct.CertExpiry = exp
	acct.CertRefreshAt = ref
	return saveProtonAccount(acct)
}

func refreshProtonServers(ctx context.Context, acct *protonAccount, proxyAddr string) ([]protonServer, error) {
	if acct == nil || acct.Mode != "account" {
		return nil, errors.New("当前为静态 WireGuard 配置模式，无需刷新账号节点目录")
	}
	api := newProtonAPIClient(acct.UID, acct.AccessToken, acct.RefreshToken, proxyAddr, 30*time.Second)
	servers, err := api.fetchLogicalServers(ctx, acct.MaxTier)
	if errors.Is(err, errProtonUnauthorized) {
		if rerr := api.refreshSession(ctx); rerr != nil {
			return nil, fmt.Errorf("Proton 会话已过期，请重新登录: %w", rerr)
		}
		acct.UID = api.uid
		acct.AccessToken = api.accessToken
		acct.RefreshToken = api.refreshToken
		_ = saveProtonAccount(acct)
		servers, err = api.fetchLogicalServers(ctx, acct.MaxTier)
	}
	if err != nil {
		return nil, err
	}
	saveProtonServersCache(servers)
	return servers, nil
}

func logoutProton(ctx context.Context, proxyAddr string) error {
	if acct, err := loadProtonAccount(); err == nil && acct.Mode == "account" && acct.UID != "" && acct.AccessToken != "" {
		api := newProtonAPIClient(acct.UID, acct.AccessToken, acct.RefreshToken, proxyAddr, 10*time.Second)
		_, _, _ = api.doJSON(ctx, http.MethodDelete, "/auth/v4", nil, nil)
	}
	return clearProtonAccount()
}

// importProtonWGConf parses a Proton-exported WireGuard .conf file and stores it
// as a static Proton exit account (fallback when Proton requires browser CAPTCHA).
func importProtonWGConf(raw string) (*protonAccount, error) {
	wg, err := parseProtonWGConf(raw)
	if err != nil {
		return nil, err
	}
	label := wg.ServerName
	if label == "" {
		label = wg.EntryIP
	}
	acct := &protonAccount{
		Mode:       "wgconf",
		Username:   "WG · " + label,
		ImportedWG: wg,
	}
	if err := saveProtonAccount(acct); err != nil {
		return nil, err
	}
	return acct, nil
}

func parseProtonWGConf(raw string) (*protonWGConfig, error) {
	cfg := &protonWGConfig{
		ClientIP:     "10.2.0.2",
		Port:         51820,
		StaticConfig: true,
	}
	section := ""
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			// Proton exports often include "# JP-FREE#12" or "# Bouncing = ..."
			comment := strings.TrimSpace(strings.TrimPrefix(line, "#"))
			if cfg.ServerName == "" && !strings.Contains(comment, "=") && len(comment) >= 2 && len(comment) <= 40 && !strings.HasPrefix(strings.ToLower(comment), "key for") {
				cfg.ServerName = comment
			}
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(line[:eq]))
		v := strings.TrimSpace(line[eq+1:])
		switch section {
		case "interface":
			switch k {
			case "privatekey":
				cfg.PrivateKey = v
			case "address":
				first := strings.TrimSpace(strings.Split(v, ",")[0])
				if slash := strings.IndexByte(first, '/'); slash > 0 {
					first = first[:slash]
				}
				if first != "" {
					cfg.ClientIP = first
				}
			}
		case "peer":
			switch k {
			case "publickey":
				cfg.PublicKey = v
			case "endpoint":
				host, portStr, err := net.SplitHostPort(v)
				if err == nil {
					cfg.EntryIP = host
					if p, perr := strconv.Atoi(portStr); perr == nil && p > 0 {
						cfg.Port = p
					}
				} else if v != "" {
					cfg.EntryIP = v
				}
			}
		}
	}
	if cfg.PrivateKey == "" || cfg.PublicKey == "" || cfg.EntryIP == "" {
		return nil, errors.New("WireGuard 配置不完整（需要 PrivateKey、PublicKey 和 Endpoint）")
	}
	return cfg, nil
}

func selectProtonServer(servers []protonServer, region, serverID string) (*protonServer, error) {
	if len(servers) == 0 {
		return nil, errors.New("Proton 节点列表为空，请先刷新节点列表")
	}
	if serverID != "" {
		for i := range servers {
			if servers[i].ID == serverID || strings.EqualFold(servers[i].Name, serverID) {
				s := servers[i]
				return &s, nil
			}
		}
	}
	reg := strings.ToUpper(strings.TrimSpace(region))
	if reg != "" {
		for i := range servers {
			if strings.EqualFold(servers[i].ExitCountry, reg) {
				s := servers[i]
				return &s, nil
			}
		}
		return nil, fmt.Errorf("未找到国家/地区为 %s 的可用 Proton 节点", reg)
	}
	s := servers[0]
	return &s, nil
}

func protonRegionsFromServers(servers []protonServer) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range servers {
		cc := strings.ToUpper(strings.TrimSpace(s.ExitCountry))
		if cc != "" && !seen[cc] {
			seen[cc] = true
			out = append(out, cc)
		}
	}
	sort.Strings(out)
	return out
}
