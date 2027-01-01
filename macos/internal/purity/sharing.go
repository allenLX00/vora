package purity

import (
	"context"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

const (
	Ping0SharedUpperMax = 10
	Ping0BodyLimit      = 256 * 1024

	ping0BrowserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// Ping0Result holds the shared-user range and IP quality attributes parsed from
// a direct https://ping0.cc/ exit response (zero CAPTCHA bypass).
type Ping0Result struct {
	IP          string
	SharedUsers string
	SharedUpper *int
	RiskScore   *int
	Residential bool
	Datacenter  bool
	Native      bool
	Broadcast   bool
}

var (
	reDigits        = regexp.MustCompile(`\d+`)
	reHTMLTag       = regexp.MustCompile(`<[^>]*>`)
	rePing0WindowIP = regexp.MustCompile(`window\.ip\s*=\s*'([^']+)'`)
	rePing0HrefIP   = regexp.MustCompile(`href="[^"]*?/ping/([0-9.]+)"`)
	rePing0IPType   = regexp.MustCompile(`(?is)<div[^>]*class="[^"]*line-iptype[^"]*"[^>]*>.*?<span[^>]*class="[^"]*label[^"]*"[^>]*>(.*?)</span>`)
	rePing0NativeIP = regexp.MustCompile(`(?is)<div[^>]*class="[^"]*line-nativeip[^"]*"[^>]*>.*?<span[^>]*class="[^"]*label[^"]*"[^>]*>(.*?)</span>`)
	rePing0Risk     = regexp.MustCompile(`(?is)class="[^"]*riskitem\s+riskcurrent[^"]*"[^>]*>\s*<span[^>]*class="[^"]*value[^"]*"[^>]*>\s*(\d+)%\s*</span>`)
	rePing0UseCount = regexp.MustCompile(`usecount="([^"]+)"`)
	rePing0UseBar   = regexp.MustCompile(`(?is)class="[^"]*usecountbar[^"]*"[^>]*>\s*(.*?)\s*</div>`)
)

func stripHTMLTags(s string) string {
	cleaned := reHTMLTag.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(strings.TrimSpace(cleaned)), " ")
}

// ParsePing0SharedUpper extracts the inclusive upper bound from ping0.cc's
// shared-user label (e.g. "1-10" -> 10, "10-100" -> 100, "1,000 - 10,000" ->
// 10000, "10000+" -> 10001). Returns nil if no bound can be parsed.
func ParsePing0SharedUpper(s string) *int {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	noComma := strings.ReplaceAll(trimmed, ",", "")
	nums := reDigits.FindAllString(noComma, -1)
	if len(nums) == 0 {
		return nil
	}
	n, err := strconv.Atoi(nums[len(nums)-1])
	if err != nil || n < 0 {
		return nil
	}
	if strings.Contains(trimmed, "+") {
		n++
	}
	return &n
}

// ParsePing0 parses https://ping0.cc/ HTML for exitIP without attempting any
// anti-bot or CAPTCHA bypass; Cloudflare/Aliyun challenges yield DiagCaptcha.
func ParsePing0(body []byte, ip string) (*Ping0Result, DiagKind) {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() {
		return nil, DiagNotIPv4
	}
	html := string(body)
	lower := strings.ToLower(html)
	if strings.Contains(lower, "cf-turnstile") ||
		strings.Contains(lower, "challenge-platform") ||
		strings.Contains(lower, "aliyuncaptchaconfig") ||
		strings.Contains(lower, "<title>just a moment...</title>") {
		return nil, DiagCaptcha
	}
	foundIP := ""
	if m := rePing0WindowIP.FindStringSubmatch(html); len(m) == 2 {
		foundIP = strings.TrimSpace(m[1])
	} else if m := rePing0HrefIP.FindStringSubmatch(html); len(m) == 2 {
		foundIP = strings.TrimSpace(m[1])
	}
	if foundIP == "" {
		return nil, DiagHTML
	}
	if !sameIP(foundIP, a.String()) {
		return nil, DiagIPMismatch
	}
	res := &Ping0Result{IP: a.String()}
	if m := rePing0IPType.FindStringSubmatch(html); len(m) == 2 {
		rawType := stripHTMLTags(m[1])
		upperType := strings.ToUpper(rawType)
		if strings.Contains(rawType, "机房") || strings.Contains(upperType, "IDC") {
			res.Datacenter = true
		} else if strings.Contains(rawType, "家庭") || strings.Contains(rawType, "住宅") {
			res.Residential = true
		}
	}
	if m := rePing0NativeIP.FindStringSubmatch(html); len(m) == 2 {
		rawNative := stripHTMLTags(m[1])
		if strings.Contains(rawNative, "广播") {
			res.Broadcast = true
		} else if strings.Contains(rawNative, "原生") {
			res.Native = true
		}
	}
	if m := rePing0Risk.FindStringSubmatch(html); len(m) == 2 {
		if score, perr := strconv.Atoi(m[1]); perr == nil && score >= 0 && score <= 100 {
			res.RiskScore = &score
		}
	}
	sharedRaw := ""
	if m := rePing0UseCount.FindStringSubmatch(html); len(m) == 2 {
		sharedRaw = stripHTMLTags(m[1])
	} else if m := rePing0UseBar.FindStringSubmatch(html); len(m) == 2 {
		sharedRaw = stripHTMLTags(m[1])
	}
	if sharedRaw != "" {
		res.SharedUsers = sharedRaw
		res.SharedUpper = ParsePing0SharedUpper(sharedRaw)
	}
	if res.SharedUpper == nil && res.RiskScore == nil && !res.Residential && !res.Datacenter && !res.Native && !res.Broadcast {
		return nil, DiagHTML
	}
	return res, DiagOK
}

// Ping0Diag fetches https://ping0.cc/ over a single standard HTTPS request
// through the Client transport (no TLS spoofing, no CAPTCHA bypass).
func (c Client) Ping0Diag(ctx context.Context, ip string) (*Ping0Result, DiagKind) {
	a, err := netip.ParseAddr(ip)
	if err != nil || !a.Is4() {
		return nil, DiagNotIPv4
	}
	endpoint := strings.TrimSpace(c.Ping0URL)
	if endpoint == "" {
		endpoint = "https://ping0.cc/"
	}
	status, b, e := c.doRaw(ctx, http.MethodGet, endpoint, nil, "", "text/html", ping0BrowserUA, Ping0BodyLimit)
	if e != nil {
		return nil, diagOf(e)
	}
	if status == http.StatusForbidden || status == http.StatusServiceUnavailable {
		return nil, DiagCaptcha
	}
	if status != http.StatusOK {
		return nil, DiagHTTPStatus
	}
	return ParsePing0(b, a.String())
}
