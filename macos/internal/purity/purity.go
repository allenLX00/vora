// Package purity ports the three independent R11 purity providers. A missing
// observation is not a clean result. All requests use an explicit client.
package purity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	FFraudThreshold = 10
	IPPureThreshold = 10
	CacheTTL        = 7 * 24 * time.Hour
	// RequestTimeout bounds one purity request. 10s: the exit-side probe
	// already waits on the tunnel, and a 5s cap turned slow-but-live exits
	// into unmeasured ones.
	RequestTimeout  = 10 * time.Second
	OverallBudget   = 20 * time.Second
	MaxConcurrent   = 8
	ShortlistLimit  = 16
	ProbePoolLimit  = 20
	MaxCacheEntries = 500
	// IPPureBodyLimit caps one IPPure response. 64 KiB: the geo payload is
	// under 1 KiB, but a proxy error page must never fill memory.
	IPPureBodyLimit = 64 * 1024
)

type Level string

func ParseLevel(s string) Level {
	switch Level(strings.ToLower(s)) {
	case "pristine", "clean", "neutral", "suspicious", "risky", "dangerous":
		return Level(strings.ToLower(s))
	default:
		return ""
	}
}
func (l Level) Vetoes() bool { return l == "suspicious" || l == "risky" || l == "dangerous" }

type Live struct {
	IP          string `json:"ip"`
	Score       *int   `json:"fraudScore,omitempty"`
	Residential *bool  `json:"isResidential,omitempty"`
	Broadcast   *bool  `json:"isBroadcast,omitempty"`
	// ASN is the numeric autonomous-system number from the IPPure record
	// (observed live as a JSON number, e.g. 13335); ASNOrg is asOrganization.
	// Both are diagnostic only: the gate never infers residential status
	// from an ASN name. A missing or misshapen asn never fails the parse.
	ASN              *int   `json:"asn,omitempty"`
	ASNOrg           string `json:"asOrganization,omitempty"`
	Ping0Shared      string `json:"ping0Shared,omitempty"`
	Ping0SharedUpper *int   `json:"ping0SharedUpper,omitempty"`
}

// UnmarshalJSON decodes a Live record leniently around asn: the observed API
// returns it as a number, but a string form ("AS14061") is also accepted.
// A malformed asn leaves ASN nil and never loses the fraud fields.
func (l *Live) UnmarshalJSON(b []byte) error {
	var w struct {
		IP               string          `json:"ip"`
		Score            *int            `json:"fraudScore"`
		Residential      *bool           `json:"isResidential"`
		Broadcast        *bool           `json:"isBroadcast"`
		ASN              json.RawMessage `json:"asn"`
		ASNOrg           string          `json:"asOrganization"`
		Ping0Shared      string          `json:"ping0Shared"`
		Ping0SharedUpper *int            `json:"ping0SharedUpper"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	l.IP, l.Score, l.Residential, l.Broadcast = w.IP, w.Score, w.Residential, w.Broadcast
	l.ASNOrg = w.ASNOrg
	l.ASN = parseASN(w.ASN)
	l.Ping0Shared, l.Ping0SharedUpper = w.Ping0Shared, w.Ping0SharedUpper
	return nil
}

func parseASN(raw json.RawMessage) *int {
	if len(raw) == 0 {
		return nil
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return &n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "AS")
		s = strings.TrimPrefix(s, "as")
		if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return &v
		}
	}
	return nil
}

// DiagKind classifies why a purity observation is unusable. DiagOK means the
// observation parsed (a missing score is reported separately as
// DiagScoreMissing, with the record still returned).
type DiagKind string

const (
	DiagOK           DiagKind = ""
	DiagNotIPv4      DiagKind = "not_ipv4"
	DiagJSON         DiagKind = "json"
	DiagIPMismatch   DiagKind = "ip_mismatch"
	DiagScoreMissing DiagKind = "score_missing"
	DiagHTTPStatus   DiagKind = "http_status"
	DiagTimeout      DiagKind = "timeout"
	DiagBodyTooLarge DiagKind = "body_too_large"
	DiagTransport    DiagKind = "transport"
	DiagHTML         DiagKind = "html"
	DiagCaptcha      DiagKind = "captcha"
)

// DiagError carries a classified transport failure out of Client.get.
type DiagError struct {
	Kind DiagKind
	Err  error
}

func (e *DiagError) Error() string { return e.Err.Error() }
func (e *DiagError) Unwrap() error { return e.Err }

// DiagKindOf extracts the classification from an error, or DiagOK when the
// error carries none.
func DiagKindOf(err error) DiagKind {
	var d *DiagError
	if errors.As(err, &d) {
		return d.Kind
	}
	return DiagOK
}

func (l *Live) Matches(ip string) bool {
	return l != nil && sameIP(l.IP, ip) && (l.Score == nil || validScore(l.Score))
}
func (l *Live) Impure() bool { return l != nil && l.Score != nil && *l.Score >= IPPureThreshold }
func sameIP(a, b string) bool {
	x, e := netip.ParseAddr(a)
	y, f := netip.ParseAddr(b)
	return e == nil && f == nil && x.Zone() == "" && y.Zone() == "" && x == y
}
func validScore(s *int) bool { return s != nil && *s >= 0 && *s <= 100 }
func ParseFFraud(body []byte, ip string) *int {
	var w struct {
		IP      string `json:"ip"`
		Success *bool  `json:"success"`
		Score   *int   `json:"fraud_score"`
	}
	if json.Unmarshal(body, &w) != nil || !sameIP(w.IP, ip) || (w.Success != nil && !*w.Success) || !validScore(w.Score) {
		return nil
	}
	return w.Score
}
func ParseIPure(body []byte) Level {
	var w struct {
		Risk struct {
			Level string `json:"level"`
		} `json:"risk"`
	}
	if json.Unmarshal(body, &w) != nil {
		return ""
	}
	return ParseLevel(w.Risk.Level)
}
func ParseIPPure(body []byte, ip string) *Live {
	l, d := ParseIPPureDiag(body, ip)
	if d == DiagJSON || d == DiagIPMismatch || d == DiagNotIPv4 {
		return nil
	}
	if l != nil && l.Score != nil && !validScore(l.Score) {
		return nil
	}
	return l
}

// ParseIPPureDiag parses an IPPure response and classifies why it is
// unusable. A response that parses but carries no score still returns its
// record (with DiagScoreMissing) so the gate — not the parser — rejects it.
func ParseIPPureDiag(body []byte, ip string) (*Live, DiagKind) {
	a, e := netip.ParseAddr(ip)
	if e != nil || !a.Is4() {
		return nil, DiagNotIPv4
	}
	var w Live
	if err := json.Unmarshal(body, &w); err != nil {
		return nil, DiagJSON
	}
	if !sameIP(w.IP, ip) {
		return nil, DiagIPMismatch
	}
	if w.Score != nil && !validScore(w.Score) {
		return nil, DiagScoreMissing
	}
	if w.Score == nil {
		return &w, DiagScoreMissing
	}
	return &w, DiagOK
}

// Client's transport is supplied by the caller; no nil/default or direct fallback.
// A copied http.Client sets redirect policy without mutating a shared client.
type Client struct {
	HTTP                                      *http.Client
	FFraudBase, IPureBase, IPPureURL, IPv4URL string
	Ping0URL                                  string
}

func NewClient(h *http.Client) Client {
	return Client{
		HTTP:       h,
		FFraudBase: "https://api.ffraud.com/public/ip/",
		IPureBase:  "https://ipure.dev/en/ip/",
		IPPureURL:  "https://my.ippure.com/v1/info",
		IPv4URL:    "https://api-ipv4.ip.sb/ip",
		Ping0URL:   "https://ping0.cc/",
	}
}
func (c Client) get(ctx context.Context, endpoint string, max int64) ([]byte, error) {
	status, b, e := c.doRaw(ctx, http.MethodGet, endpoint, nil, "", "application/json", "", max)
	if e != nil {
		return nil, e
	}
	if status != http.StatusOK {
		return nil, &DiagError{Kind: DiagHTTPStatus, Err: errors.New("purity HTTP non-200")}
	}
	return b, nil
}

func (c Client) doRaw(ctx context.Context, method, endpoint string, body io.Reader, contentType, accept, userAgent string, max int64) (int, []byte, error) {
	if c.HTTP == nil || c.HTTP.Transport == nil {
		return 0, nil, errors.New("explicit purity transport required")
	}
	ctx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	h := *c.HTTP
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return 0, nil, e
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	r, e := h.Do(req)
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) || isTimeoutErr(e) {
			return 0, nil, &DiagError{Kind: DiagTimeout, Err: e}
		}
		return 0, nil, e
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, max+1))
	if e != nil {
		return r.StatusCode, nil, e
	}
	if int64(len(b)) > max {
		return r.StatusCode, nil, &DiagError{Kind: DiagBodyTooLarge, Err: errors.New("purity body too large")}
	}
	return r.StatusCode, b, nil
}

func isTimeoutErr(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
func validIP(ip string) bool { a, e := netip.ParseAddr(ip); return e == nil && a.Zone() == "" }

// diagOf classifies a fetch error: a wrapped DiagError keeps its kind, any
// other transport failure is DiagTransport.
func diagOf(err error) DiagKind {
	if k := DiagKindOf(err); k != DiagOK {
		return k
	}
	return DiagTransport
}

func (c Client) FFraud(ctx context.Context, ip string) *int {
	s, _ := c.FFraudDiag(ctx, ip)
	return s
}

// FFraudDiag fetches the FFraud score and classifies why it is unavailable.
func (c Client) FFraudDiag(ctx context.Context, ip string) (*int, DiagKind) {
	if !validIP(ip) {
		return nil, DiagNotIPv4
	}
	b, e := c.get(ctx, c.FFraudBase+url.PathEscape(ip), 65536)
	if e != nil {
		return nil, diagOf(e)
	}
	s, d := ParseFFraudDiag(b, ip)
	return s, d
}

// ParseFFraudDiag parses an FFraud response and classifies why it yields no
// score. A body that parses but carries no valid score is a missing score,
// not a transport failure.
func ParseFFraudDiag(body []byte, ip string) (*int, DiagKind) {
	var w struct {
		IP      string `json:"ip"`
		Success *bool  `json:"success"`
		Score   *int   `json:"fraud_score"`
	}
	if err := json.Unmarshal(body, &w); err != nil {
		return nil, DiagJSON
	}
	if !sameIP(w.IP, ip) {
		return nil, DiagIPMismatch
	}
	if w.Success != nil && !*w.Success {
		return nil, DiagScoreMissing
	}
	if !validScore(w.Score) {
		return nil, DiagScoreMissing
	}
	return w.Score, DiagOK
}
func (c Client) IPure(ctx context.Context, ip string) Level {
	if !validIP(ip) {
		return ""
	}
	b, e := c.get(ctx, c.IPureBase+url.PathEscape(ip)+".json", 65536)
	if e != nil {
		return ""
	}
	return ParseIPure(b)
}
func (c Client) IPPure(ctx context.Context, ip string) *Live {
	l, _ := c.IPPureDiag(ctx, ip)
	return l
}

// IPPureDiag fetches the IPPure record and classifies why it is unavailable.
func (c Client) IPPureDiag(ctx context.Context, ip string) (*Live, DiagKind) {
	a, e := netip.ParseAddr(ip)
	if e != nil || !a.Is4() {
		return nil, DiagNotIPv4
	}
	b, e := c.get(ctx, c.IPPureURL, IPPureBodyLimit)
	if e != nil {
		return nil, diagOf(e)
	}
	return ParseIPPureDiag(b, ip)
}

// IPv4 resolves the caller's IPv4 through the same explicitly routed client.
// A different address from IPPure is never accepted as evidence.
func (c Client) IPv4(ctx context.Context) string {
	b, e := c.get(ctx, c.IPv4URL, 128)
	if e != nil {
		return ""
	}
	a, e := netip.ParseAddr(strings.TrimSpace(string(b)))
	if e != nil || !a.Is4() {
		return ""
	}
	return a.String()
}
