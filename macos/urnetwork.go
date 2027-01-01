package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	urNetAPIBase        = "https://api.bringyour.com"
	urNetSettingsWebURL = "https://ur.io/app/account/settings"

	urNetAccountFileName = "urnetwork-account.json"
	urNetLocCacheName    = "urnetwork-locations.json"
	urNetLocCacheTTL     = 6 * time.Hour
	urNetProvCacheName   = "urnetwork-cache.json"
	urNetProvCacheTTL    = 24 * time.Hour
	urNetManagedFileName = "urnetwork-managed.json"

	urNetMaxFreeCandidates = 5
	urNetMaxProCandidates  = 8
)

type urNetAccount struct {
	UserID       string    `json:"user_id"`
	Label        string    `json:"label"`
	EncKey       string    `json:"enc_key"`
	Pro          bool      `json:"pro"`
	SlotLimit    int       `json:"slot_limit"`
	CreatePerMin int       `json:"create_per_min"`
	UpdatedAt    time.Time `json:"updated_at"`
	APIKey       string    `json:"-"`
}

type urNetLocation struct {
	LocationID    string `json:"location_id"`
	CountryCode   string `json:"country_code"`
	Name          string `json:"name"`
	ProviderCount int    `json:"provider_count"`
}

type urNetProvider struct {
	ClientID         string   `json:"client_id"`
	Region           string   `json:"region,omitempty"`
	City             string   `json:"city,omitempty"`
	Tier             int      `json:"tier,omitempty"`
	EstimatedBps     int64    `json:"estimated_bytes_per_second,omitempty"`
	ReputationFailed []string `json:"reputation_failed_names,omitempty"`
}

type urNetProxy struct {
	ClientID    string `json:"client_id"`
	ProviderID  string `json:"provider_id,omitempty"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	HttpsPort   int    `json:"https_port,omitempty"`
	Token       string `json:"token"`
	Country     string `json:"country,omitempty"`
	ExitIP      string `json:"exit_ip,omitempty"`
	ISP         string `json:"isp,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	OwnedByXEHN bool   `json:"owned_by_xehn,omitempty"`
}

func (p urNetProxy) endpoint() string {
	return fmt.Sprintf("%s:%d", p.Host, p.Port)
}

type urNetAccountStatus struct {
	Pro          bool         `json:"pro"`
	SlotLimit    int          `json:"slot_limit"`
	CreatePerMin int          `json:"create_per_min"`
	Proxies      []urNetProxy `json:"proxies"`
}

type urNetProvCacheEntry struct {
	Kind string    `json:"kind"` // "ok" | "dead" | "bad" | "dirty"
	IP   string    `json:"ip,omitempty"`
	ISP  string    `json:"isp,omitempty"`
	At   time.Time `json:"at"`
}

type urNetRateLimitError struct {
	PerMin int
}

func (e *urNetRateLimitError) Error() string {
	return fmt.Sprintf("URnetwork 创建速率受限（每分钟最多 %d 个）", e.PerMin)
}

type urNetSlotLimitError struct {
	Cap int
}

func (e *urNetSlotLimitError) Error() string {
	return fmt.Sprintf("URnetwork 账号代理槽位已满（上限 %d 个）", e.Cap)
}

type urNetRejectError struct {
	Message string
}

func (e *urNetRejectError) Error() string {
	if e.Message == "" {
		return "URnetwork 拒绝创建代理"
	}
	return "URnetwork 拒绝创建代理: " + e.Message
}

func maskURNetLabel(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= 2 {
		return string(r) + "******"
	}
	return string(r[:2]) + "******"
}

func urNetShortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

func urNetFilePath(name string) (string, error) {
	d, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, name), nil
}

func writeURNetJSON(name string, v any) error {
	p, err := urNetFilePath(name)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func loadURNetAccount() (*urNetAccount, error) {
	p, err := urNetFilePath(urNetAccountFileName)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var acct urNetAccount
	if err := json.Unmarshal(raw, &acct); err != nil {
		return nil, err
	}
	if acct.EncKey == "" {
		return nil, fmt.Errorf("URnetwork 账号凭证为空")
	}
	key, err := urNetUnprotect(acct.EncKey)
	if err != nil {
		return nil, fmt.Errorf("解密 URnetwork API Key 失败: %w", err)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("URnetwork API Key 为空")
	}
	acct.APIKey = key
	if acct.SlotLimit <= 0 {
		if acct.Pro {
			acct.SlotLimit = 20
		} else {
			acct.SlotLimit = 1
		}
	}
	if acct.CreatePerMin <= 0 {
		if acct.Pro {
			acct.CreatePerMin = 20
		} else {
			acct.CreatePerMin = 5
		}
	}
	return &acct, nil
}

func saveURNetAccount(acct *urNetAccount) error {
	if acct == nil || strings.TrimSpace(acct.APIKey) == "" {
		return fmt.Errorf("URnetwork API Key 不能为空")
	}
	cp := *acct
	cp.APIKey = strings.TrimSpace(acct.APIKey)
	enc, err := urNetProtect(cp.APIKey)
	if err != nil {
		return err
	}
	cp.EncKey = enc
	cp.UpdatedAt = time.Now()
	if cp.SlotLimit <= 0 {
		if cp.Pro {
			cp.SlotLimit = 20
		} else {
			cp.SlotLimit = 1
		}
	}
	if cp.CreatePerMin <= 0 {
		if cp.Pro {
			cp.CreatePerMin = 20
		} else {
			cp.CreatePerMin = 5
		}
	}
	return writeURNetJSON(urNetAccountFileName, cp)
}

func clearURNetAccount() error {
	p, err := urNetFilePath(urNetAccountFileName)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

type urNetLocationsFile struct {
	At        time.Time       `json:"at"`
	Locations []urNetLocation `json:"locations"`
}

func loadURNetLocationsCache() ([]urNetLocation, time.Time) {
	p, err := urNetFilePath(urNetLocCacheName)
	if err != nil {
		return nil, time.Time{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, time.Time{}
	}
	var f urNetLocationsFile
	if json.Unmarshal(raw, &f) != nil {
		return nil, time.Time{}
	}
	return f.Locations, f.At
}

func saveURNetLocationsCache(locs []urNetLocation) {
	_ = writeURNetJSON(urNetLocCacheName, urNetLocationsFile{
		At:        time.Now(),
		Locations: locs,
	})
}

var urNetCacheMu sync.Mutex

func loadURNetProvCache() map[string]urNetProvCacheEntry {
	urNetCacheMu.Lock()
	defer urNetCacheMu.Unlock()
	p, err := urNetFilePath(urNetProvCacheName)
	if err != nil {
		return map[string]urNetProvCacheEntry{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return map[string]urNetProvCacheEntry{}
	}
	var m map[string]urNetProvCacheEntry
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]urNetProvCacheEntry{}
	}
	return m
}

func saveURNetProvCache(m map[string]urNetProvCacheEntry) {
	urNetCacheMu.Lock()
	defer urNetCacheMu.Unlock()
	now := time.Now()
	pruned := make(map[string]urNetProvCacheEntry, len(m))
	for k, v := range m {
		if !v.At.IsZero() && now.Sub(v.At) <= urNetProvCacheTTL {
			pruned[k] = v
		}
	}
	_ = writeURNetJSON(urNetProvCacheName, pruned)
}

func markURNetProvider(providerID, kind, ip, isp string) {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return
	}
	m := loadURNetProvCache()
	m[providerID] = urNetProvCacheEntry{
		Kind: kind,
		IP:   ip,
		ISP:  isp,
		At:   time.Now(),
	}
	saveURNetProvCache(m)
}

var urNetManagedMu sync.Mutex

func loadURNetManaged() map[string]urNetProxy {
	urNetManagedMu.Lock()
	defer urNetManagedMu.Unlock()
	p, err := urNetFilePath(urNetManagedFileName)
	if err != nil {
		return map[string]urNetProxy{}
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return map[string]urNetProxy{}
	}
	var m map[string]urNetProxy
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]urNetProxy{}
	}
	return m
}

func saveURNetManaged(m map[string]urNetProxy) {
	urNetManagedMu.Lock()
	defer urNetManagedMu.Unlock()
	if m == nil {
		m = map[string]urNetProxy{}
	}
	_ = writeURNetJSON(urNetManagedFileName, m)
}

func rememberURNetManaged(p urNetProxy) {
	if p.ClientID == "" {
		return
	}
	m := loadURNetManaged()
	m[p.ClientID] = p
	saveURNetManaged(m)
}

func forgetURNetManaged(clientID string) {
	if clientID == "" {
		return
	}
	m := loadURNetManaged()
	delete(m, clientID)
	saveURNetManaged(m)
}

func urNetBatchKey(clientID string) string {
	if len(clientID) >= 7 {
		return clientID[:7]
	}
	return clientID
}

// rankURNetProviders applies ur-jiakuan-youxuan's provider pre-screening:
// drops reputation-flagged nodes, recently dead/bad/dirty nodes, batches
// with >=2 failures and no passes in the last 24h, demotes suspected bulk
// farms (>=6 sequential-ID providers in the same batch), and sorts by tier and
// estimated throughput.
func rankURNetProviders(provs []urNetProvider, cache map[string]urNetProvCacheEntry, now time.Time) []urNetProvider {
	cBad := make(map[string]int)
	cOk := make(map[string]bool)
	for id, e := range cache {
		if e.At.IsZero() || now.Sub(e.At) > urNetProvCacheTTL || now.Sub(e.At) < 0 {
			continue
		}
		bk := urNetBatchKey(id)
		switch e.Kind {
		case "dead", "bad", "dirty":
			cBad[bk]++
		case "ok":
			cOk[bk] = true
		}
	}

	filtered := make([]urNetProvider, 0, len(provs))
	for _, p := range provs {
		if p.ClientID == "" || len(p.ReputationFailed) > 0 {
			continue
		}
		if e, ok := cache[p.ClientID]; ok && !e.At.IsZero() && now.Sub(e.At) >= 0 && now.Sub(e.At) <= urNetProvCacheTTL {
			if e.Kind == "dead" || e.Kind == "bad" || e.Kind == "dirty" {
				continue
			}
		}
		bk := urNetBatchKey(p.ClientID)
		if cBad[bk] >= 2 && !cOk[bk] {
			continue
		}
		filtered = append(filtered, p)
	}

	batchSize := make(map[string]int, len(filtered))
	for _, p := range filtered {
		batchSize[urNetBatchKey(p.ClientID)]++
	}

	sort.SliceStable(filtered, func(i, j int) bool {
		ai, aj := filtered[i], filtered[j]
		fi := batchSize[urNetBatchKey(ai.ClientID)] >= 6
		fj := batchSize[urNetBatchKey(aj.ClientID)] >= 6
		if fi != fj {
			return !fi
		}
		if ai.Tier != aj.Tier {
			return ai.Tier < aj.Tier
		}
		if ai.EstimatedBps != aj.EstimatedBps {
			return ai.EstimatedBps > aj.EstimatedBps
		}
		return ai.ClientID < aj.ClientID
	})
	return filtered
}

type urNetAPI struct {
	BaseURL string
	APIKey  string
	Client  *http.Client
}

func newURNetAPI(apiKey, proxyAddr string, timeout time.Duration) *urNetAPI {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	var transport http.RoundTripper
	if proxyAddr = strings.TrimSpace(proxyAddr); proxyAddr != "" {
		if !strings.Contains(proxyAddr, "://") {
			proxyAddr = "http://" + proxyAddr
		}
		if pu, err := url.Parse(proxyAddr); err == nil {
			transport = &http.Transport{Proxy: http.ProxyURL(pu)}
		}
	}
	return &urNetAPI{
		BaseURL: urNetAPIBase,
		APIKey:  strings.TrimSpace(apiKey),
		Client: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
	}
}

type urNetAPIError struct {
	Message string `json:"message"`
}

func (a *urNetAPI) callJSON(ctx context.Context, method, path string, body any, bearer string, out any) error {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	base := strings.TrimRight(a.BaseURL, "/")
	if base == "" {
		base = urNetAPIBase
	}
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var bodyReader io.Reader
		if payload != nil {
			bodyReader = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, base+path, bodyReader)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "xehn/"+shortVersion())
		req.Header.Set("Accept", "application/json")
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := a.Client.Do(req)
		if err != nil {
			lastErr = err
			if attempt < 3 && ctx.Err() == nil {
				timer := time.NewTimer(1500 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
				continue
			}
			return fmt.Errorf("无法连接 URnetwork 接口（%w）", lastErr)
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
			if attempt < 3 && ctx.Err() == nil {
				timer := time.NewTimer(1500 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
				continue
			}
			return fmt.Errorf("读取 URnetwork 接口响应失败: %w", rerr)
		}
		if resp.StatusCode >= 400 {
			msg := strings.TrimSpace(string(raw))
			var errObj struct {
				Error *urNetAPIError `json:"error"`
			}
			if json.Unmarshal(raw, &errObj) == nil && errObj.Error != nil && errObj.Error.Message != "" {
				msg = errObj.Error.Message
			}
			return fmt.Errorf("接口 %s 返回 HTTP %d: %s", path, resp.StatusCode, msg)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("解析 URnetwork 接口 %s 失败: %w", path, err)
			}
		}
		return nil
	}
	return lastErr
}

func (a *urNetAPI) CodeLogin(ctx context.Context, code string) (string, error) {
	var res struct {
		ByJWT string         `json:"by_jwt"`
		Error *urNetAPIError `json:"error"`
	}
	err := a.callJSON(ctx, http.MethodPost, "/auth/code-login", map[string]string{
		"auth_code": strings.TrimSpace(code),
	}, "", &res)
	if err != nil {
		return "", err
	}
	if res.ByJWT == "" {
		msg := ""
		if res.Error != nil {
			msg = res.Error.Message
		}
		if msg != "" {
			return "", fmt.Errorf("授权码无效或已过期（5 分钟有效）：%s", msg)
		}
		return "", fmt.Errorf("授权码无效或已过期（5 分钟有效），请在 ur.io 重新生成后再试")
	}
	return res.ByJWT, nil
}

func (a *urNetAPI) CreateAPIKey(ctx context.Context, jwt string) (string, error) {
	var res struct {
		APIKey string         `json:"api_key"`
		Error  *urNetAPIError `json:"error"`
	}
	err := a.callJSON(ctx, http.MethodPost, "/account/api-key", map[string]string{
		"name": "xehn-" + time.Now().Format("0102"),
	}, jwt, &res)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(res.APIKey) == "" {
		msg := ""
		if res.Error != nil {
			msg = res.Error.Message
		}
		return "", fmt.Errorf("创建 API Key 失败: %s", msg)
	}
	return strings.TrimSpace(res.APIKey), nil
}

func (a *urNetAPI) NetworkUser(ctx context.Context) (userID, label string, err error) {
	var res struct {
		NetworkUser *struct {
			UserID      string `json:"user_id"`
			UserAuth    string `json:"user_auth"`
			NetworkName string `json:"network_name"`
		} `json:"network_user"`
		Error *urNetAPIError `json:"error"`
	}
	if err := a.callJSON(ctx, http.MethodGet, "/network/user", nil, a.APIKey, &res); err != nil {
		return "", "", err
	}
	if res.NetworkUser == nil {
		msg := ""
		if res.Error != nil {
			msg = res.Error.Message
		}
		return "", "", fmt.Errorf("读取 URnetwork 用户信息失败: %s", msg)
	}
	label = strings.TrimSpace(res.NetworkUser.UserAuth)
	if label == "" {
		label = strings.TrimSpace(res.NetworkUser.NetworkName)
	}
	return strings.TrimSpace(res.NetworkUser.UserID), label, nil
}

func (a *urNetAPI) Locations(ctx context.Context) ([]urNetLocation, error) {
	var res struct {
		Locations []struct {
			LocationID    string `json:"location_id"`
			LocationType  string `json:"location_type"`
			CountryCode   string `json:"country_code"`
			Name          string `json:"name"`
			ProviderCount int    `json:"provider_count"`
		} `json:"locations"`
		Error *urNetAPIError `json:"error"`
	}
	if err := a.callJSON(ctx, http.MethodGet, "/network/provider-locations", nil, "", &res); err != nil {
		return nil, err
	}
	if res.Error != nil && res.Error.Message != "" {
		return nil, fmt.Errorf("读取 URnetwork 地区列表失败: %s", res.Error.Message)
	}
	out := make([]urNetLocation, 0, len(res.Locations))
	for _, l := range res.Locations {
		if l.LocationType != "country" {
			continue
		}
		cc := strings.ToUpper(strings.TrimSpace(l.CountryCode))
		if cc == "" || l.LocationID == "" {
			continue
		}
		out = append(out, urNetLocation{
			LocationID:    l.LocationID,
			CountryCode:   cc,
			Name:          strings.TrimSpace(l.Name),
			ProviderCount: l.ProviderCount,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ProviderCount != out[j].ProviderCount {
			return out[i].ProviderCount > out[j].ProviderCount
		}
		return out[i].CountryCode < out[j].CountryCode
	})
	return out, nil
}

func parseReputationFailed(raw json.RawMessage) []string {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	var arr []string
	if json.Unmarshal(raw, &arr) == nil {
		var out []string
		for _, s := range arr {
			if strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	}
	var one string
	if json.Unmarshal(raw, &one) == nil && strings.TrimSpace(one) != "" {
		return []string{strings.TrimSpace(one)}
	}
	return nil
}

func (a *urNetAPI) FindProviders(ctx context.Context, locationID string, maxCount int) ([]urNetProvider, error) {
	if maxCount <= 0 {
		maxCount = 400
	}
	seen := map[string]bool{}
	exclude := make([]string, 0, maxCount)
	all := make([]urNetProvider, 0, maxCount)

	for round := 0; round < 10 && len(all) < maxCount; round++ {
		if ctx.Err() != nil {
			break
		}
		batchCap := 200
		if rem := maxCount - len(all); rem < batchCap {
			batchCap = rem
		}
		reqBody := map[string]any{
			"specs":              []map[string]string{{"location_id": locationID}},
			"count":              batchCap,
			"exclude_client_ids": exclude,
		}
		var res struct {
			Providers []struct {
				ClientID string `json:"client_id"`
				Tier     int    `json:"tier"`
				EstBps   int64  `json:"estimated_bytes_per_second"`
				Location struct {
					Region string `json:"region"`
					City   string `json:"city"`
				} `json:"location"`
				ReputationFailed json.RawMessage `json:"reputation_failed_names"`
			} `json:"providers"`
			Error *urNetAPIError `json:"error"`
		}
		if err := a.callJSON(ctx, http.MethodPost, "/network/find-providers2", reqBody, a.APIKey, &res); err != nil {
			return nil, err
		}
		if res.Error != nil && res.Error.Message != "" {
			return nil, fmt.Errorf("枚举 URnetwork 提供商失败: %s", res.Error.Message)
		}
		added := 0
		for _, p := range res.Providers {
			if p.ClientID == "" || seen[p.ClientID] {
				continue
			}
			seen[p.ClientID] = true
			exclude = append(exclude, p.ClientID)
			all = append(all, urNetProvider{
				ClientID:         p.ClientID,
				Region:           strings.TrimSpace(p.Location.Region),
				City:             strings.TrimSpace(p.Location.City),
				Tier:             p.Tier,
				EstimatedBps:     p.EstBps,
				ReputationFailed: parseReputationFailed(p.ReputationFailed),
			})
			added++
		}
		if added == 0 {
			break
		}
	}
	return all, nil
}

type urNetProxyClientJSON struct {
	ClientID      string `json:"client_id"`
	ProxyHost     string `json:"proxy_host"`
	HttpProxyPort int    `json:"http_proxy_port"`
	HttpsPort     int    `json:"https_proxy_port"`
	HttpProxyURL  string `json:"http_proxy_url"`
	AuthToken     string `json:"auth_token"`
}

func parseURNetProxyClient(pc *urNetProxyClientJSON, fallbackClientID string) urNetProxy {
	p := urNetProxy{
		ClientID:  strings.TrimSpace(fallbackClientID),
		Host:      strings.TrimSpace(pc.ProxyHost),
		Port:      pc.HttpProxyPort,
		HttpsPort: pc.HttpsPort,
		Token:     strings.TrimSpace(pc.AuthToken),
	}
	if p.ClientID == "" {
		p.ClientID = strings.TrimSpace(pc.ClientID)
	}
	if rawURL := strings.TrimSpace(pc.HttpProxyURL); rawURL != "" {
		if u, err := url.Parse(rawURL); err == nil {
			if h := u.Hostname(); h != "" {
				p.Host = h
			}
			if pt, perr := strconv.Atoi(u.Port()); perr == nil && pt > 0 {
				p.Port = pt
			}
		}
	}
	return p
}

func (a *urNetAPI) ListProxies(ctx context.Context) (urNetAccountStatus, error) {
	var res struct {
		Plan *struct {
			Pro bool `json:"pro"`
		} `json:"plan"`
		Clients []struct {
			ClientID    string                `json:"client_id"`
			CreateTime  string                `json:"create_time"`
			ProxyClient *urNetProxyClientJSON `json:"proxy_client"`
		} `json:"clients"`
		Error *urNetAPIError `json:"error"`
	}
	if err := a.callJSON(ctx, http.MethodGet, "/network/proxies", nil, a.APIKey, &res); err != nil {
		return urNetAccountStatus{}, err
	}
	if res.Error != nil && res.Error.Message != "" {
		return urNetAccountStatus{}, fmt.Errorf("读取 URnetwork 代理列表失败: %s", res.Error.Message)
	}
	pro := res.Plan != nil && res.Plan.Pro
	slotLimit := 1
	createPerMin := 5
	if pro {
		slotLimit = 20
		createPerMin = 20
	}
	managed := loadURNetManaged()
	proxies := make([]urNetProxy, 0, len(res.Clients))
	for _, c := range res.Clients {
		if c.ProxyClient == nil {
			continue
		}
		p := parseURNetProxyClient(c.ProxyClient, c.ClientID)
		p.CreatedAt = c.CreateTime
		if mp, ok := managed[p.ClientID]; ok {
			p.OwnedByXEHN = mp.OwnedByXEHN
			if p.ProviderID == "" {
				p.ProviderID = mp.ProviderID
			}
			if p.Country == "" {
				p.Country = mp.Country
			}
			if p.ExitIP == "" {
				p.ExitIP = mp.ExitIP
			}
			if p.ISP == "" {
				p.ISP = mp.ISP
			}
		}
		proxies = append(proxies, p)
	}
	return urNetAccountStatus{
		Pro:          pro,
		SlotLimit:    slotLimit,
		CreatePerMin: createPerMin,
		Proxies:      proxies,
	}, nil
}

var (
	reURNetRateLimit = regexp.MustCompile(`allows (\d+) new prox\w* a minute`)
	reURNetSlotLimit = regexp.MustCompile(`limit of (\d+) active prox`)
)

func (a *urNetAPI) CreateProxy(ctx context.Context, connectLocationID map[string]any) (*urNetProxy, error) {
	reqBody := map[string]any{
		"proxy_config": map[string]any{
			"initial_device_state": map[string]any{
				"location": map[string]any{
					"connect_location_id": connectLocationID,
				},
			},
		},
	}
	var res struct {
		ClientID          string                `json:"client_id"`
		ProxyConfigResult *urNetProxyClientJSON `json:"proxy_config_result"`
		Error             *urNetAPIError        `json:"error"`
	}
	if err := a.callJSON(ctx, http.MethodPost, "/network/auth-client", reqBody, a.APIKey, &res); err != nil {
		return nil, err
	}
	if res.Error != nil && res.Error.Message != "" {
		msg := res.Error.Message
		if m := reURNetRateLimit.FindStringSubmatch(msg); len(m) == 2 {
			n, _ := strconv.Atoi(m[1])
			return nil, &urNetRateLimitError{PerMin: n}
		}
		if m := reURNetSlotLimit.FindStringSubmatch(msg); len(m) == 2 {
			n, _ := strconv.Atoi(m[1])
			return nil, &urNetSlotLimitError{Cap: n}
		}
		return nil, &urNetRejectError{Message: msg}
	}
	if res.ProxyConfigResult == nil {
		return nil, fmt.Errorf("URnetwork 返回缺少 proxy_config_result")
	}
	p := parseURNetProxyClient(res.ProxyConfigResult, res.ClientID)
	if p.Host == "" || p.Port <= 0 || p.Token == "" || p.ClientID == "" {
		return nil, fmt.Errorf("URnetwork 返回代理参数不完整")
	}
	return &p, nil
}

func (a *urNetAPI) RemoveProxy(ctx context.Context, clientID string) error {
	if strings.TrimSpace(clientID) == "" {
		return nil
	}
	var res struct {
		Error *urNetAPIError `json:"error"`
	}
	if err := a.callJSON(ctx, http.MethodPost, "/network/remove-client", map[string]string{
		"client_id": clientID,
	}, a.APIKey, &res); err != nil {
		return err
	}
	if res.Error != nil && res.Error.Message != "" {
		return fmt.Errorf("删除 URnetwork 代理失败: %s", res.Error.Message)
	}
	forgetURNetManaged(clientID)
	return nil
}

func urNetRemoveBestEffort(api *urNetAPI, clientID string) {
	if api == nil || strings.TrimSpace(clientID) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = api.RemoveProxy(ctx, clientID)
}

func loginURNetWithCode(ctx context.Context, code, proxyAddr string) (*urNetAccount, urNetAccountStatus, error) {
	api := newURNetAPI("", proxyAddr, 20*time.Second)
	jwt, err := api.CodeLogin(ctx, code)
	if err != nil {
		return nil, urNetAccountStatus{}, err
	}
	key, err := api.CreateAPIKey(ctx, jwt)
	if err != nil {
		return nil, urNetAccountStatus{}, err
	}
	return loginURNetWithKey(ctx, key, proxyAddr)
}

func loginURNetWithKey(ctx context.Context, key, proxyAddr string) (*urNetAccount, urNetAccountStatus, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, urNetAccountStatus{}, fmt.Errorf("API Key 不能为空")
	}
	api := newURNetAPI(key, proxyAddr, 20*time.Second)
	uid, label, err := api.NetworkUser(ctx)
	if err != nil {
		return nil, urNetAccountStatus{}, err
	}
	if uid == "" {
		uid = "key-" + urNetShortHash(key)
	}
	if label == "" {
		label = uid
	}
	status, err := api.ListProxies(ctx)
	if err != nil {
		return nil, urNetAccountStatus{}, err
	}
	acct := &urNetAccount{
		UserID:       uid,
		Label:        label,
		APIKey:       key,
		Pro:          status.Pro,
		SlotLimit:    status.SlotLimit,
		CreatePerMin: status.CreatePerMin,
		UpdatedAt:    time.Now(),
	}
	if err := saveURNetAccount(acct); err != nil {
		return nil, urNetAccountStatus{}, err
	}
	return acct, status, nil
}

type urNetRateLimiter struct {
	mu    sync.Mutex
	times []time.Time
}

func (l *urNetRateLimiter) Wait(ctx context.Context, perMin int, logf func(string)) error {
	if perMin <= 0 {
		perMin = 5
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		l.mu.Lock()
		now := time.Now()
		cutoff := now.Add(-61 * time.Second)
		kept := l.times[:0]
		for _, t := range l.times {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		l.times = kept
		if len(l.times) < perMin {
			l.mu.Unlock()
			return nil
		}
		wait := l.times[0].Add(61 * time.Second).Sub(now)
		l.mu.Unlock()
		if wait <= 0 {
			continue
		}
		if logf != nil {
			logf(fmt.Sprintf("URnetwork 每分钟最多创建 %d 个代理，等待 %d 秒…", perMin, int(wait.Seconds())+1))
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (l *urNetRateLimiter) Record() {
	l.mu.Lock()
	l.times = append(l.times, time.Now())
	l.mu.Unlock()
}

func isURNetRateLimitErr(err error) (*urNetRateLimitError, bool) {
	var rl *urNetRateLimitError
	return rl, errors.As(err, &rl)
}
