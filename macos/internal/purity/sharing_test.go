package purity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func shInt(v int) *int    { return &v }
func shBool(v bool) *bool { return &v }

func shCleanVerdict(ip string) Verdict {
	return Evaluate(&Live{
		IP:          ip,
		Score:       shInt(5),
		Residential: shBool(true),
		Broadcast:   shBool(false),
	}, shInt(2), Level("pristine"), ip)
}

func TestParsePing0SharedUpper(t *testing.T) {
	cases := []struct {
		in   string
		want *int
	}{
		{"1-10", shInt(10)},
		{"10-100", shInt(100)},
		{"1,000 - 10,000", shInt(10000)},
		{"10000+", shInt(10001)},
		{"N/A", nil},
		{"", nil},
	}
	for _, tc := range cases {
		got := ParsePing0SharedUpper(tc.in)
		if tc.want == nil {
			if got != nil {
				t.Fatalf("ParsePing0SharedUpper(%q)=%d, want nil", tc.in, *got)
			}
		} else if got == nil || *got != *tc.want {
			t.Fatalf("ParsePing0SharedUpper(%q)=%v, want %d", tc.in, got, *tc.want)
		}
	}
}

func TestParsePing0AndApplyPing0(t *testing.T) {
	var htmlResp string
	var statusResp int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if statusResp != 0 {
			w.WriteHeader(statusResp)
		}
		_, _ = w.Write([]byte(htmlResp))
	}))
	defer srv.Close()

	c := NewClient(srv.Client())
	c.Ping0URL = srv.URL + "/ping0"
	ctx := context.Background()
	ip := "106.72.100.10"

	// 1. Clean 1-10 passes ApplyPing0 and appends Ping0 共享 1-10.
	statusResp = http.StatusOK
	htmlResp = `<script>window.ip = '106.72.100.10';</script>
		<div class="line line-iptype"><span class="label">家庭宽带 IP</span></div>
		<div class="line line-nativeip"><span class="label">原生 IP</span></div>
		<div class="riskitem riskcurrent"><span class="value">12%</span></div>
		<div class="usecountbar" usecount="1-10">1-10</div>`
	p0, dk := c.Ping0Diag(ctx, ip)
	if dk != DiagOK || p0 == nil || !p0.Residential || !p0.Native || p0.Datacenter || p0.Broadcast || *p0.RiskScore != 12 || p0.SharedUsers != "1-10" || *p0.SharedUpper != 10 {
		t.Fatalf("clean ping0=%+v dk=%s", p0, dk)
	}
	v := ApplyPing0(shCleanVerdict(ip), p0)
	if !v.Pass || !strings.Contains(v.Detail, "Ping0 共享 1-10") {
		t.Fatalf("expected ApplyPing0 pass, got %+v", v)
	}

	// 2. High-shared 10-100 / 1000-10000 / 10000+ fail ApplyPing0 with ReasonPing0SharedUsers.
	for _, sample := range []struct {
		snippet string
		upper   int
	}{
		{`<div usecount="10-100"></div>`, 100},
		{`<div usecount="1000 - 10000"></div>`, 10000},
		{`<div class="usecountbar"> <span>10000+</span> </div>`, 10001},
	} {
		htmlResp = `<script>window.ip = '106.72.100.10';</script>` + sample.snippet
		p0Bad, dk := c.Ping0Diag(ctx, ip)
		if dk != DiagOK || p0Bad == nil || p0Bad.SharedUpper == nil || *p0Bad.SharedUpper != sample.upper {
			t.Fatalf("sample %q got=%+v dk=%s", sample.snippet, p0Bad, dk)
		}
		vBad := ApplyPing0(shCleanVerdict(ip), p0Bad)
		if vBad.Pass || !containsReason(vBad.Reasons, ReasonPing0SharedUsers) {
			t.Fatalf("expected %s for %q, got %+v", ReasonPing0SharedUsers, sample.snippet, vBad)
		}
	}

	// 3. Cloudflare Turnstile / Aliyun CAPTCHA / Just a moment / HTTP 403 -> DiagCaptcha, ApplyPing0(clean, nil) stays Pass==true.
	for _, chal := range []struct {
		status int
		body   string
	}{
		{http.StatusOK, `<html><body><div class="cf-turnstile"></div></body></html>`},
		{http.StatusOK, `<html><script>window.AliyunCaptchaConfig={};</script></html>`},
		{http.StatusOK, `<html><head><title>Just a moment...</title></head></html>`},
		{http.StatusForbidden, `forbidden`},
	} {
		statusResp = chal.status
		htmlResp = chal.body
		p0Cap, dk := c.Ping0Diag(ctx, ip)
		if dk != DiagCaptcha || p0Cap != nil {
			t.Fatalf("challenge (%d) got %+v dk=%s, want DiagCaptcha", chal.status, p0Cap, dk)
		}
	}
	vNeutral := ApplyPing0(shCleanVerdict(ip), nil)
	if !vNeutral.Pass {
		t.Fatalf("expected neutral pass when Ping0 is nil (captcha): %+v", vNeutral)
	}

	// 4. IP mismatch -> DiagIPMismatch.
	statusResp = http.StatusOK
	htmlResp = `<script>window.ip = '198.51.100.77';</script><div usecount="1-10"></div>`
	p0Mis, dk := c.Ping0Diag(ctx, ip)
	if dk != DiagIPMismatch || p0Mis != nil {
		t.Fatalf("expected DiagIPMismatch, got %+v dk=%s", p0Mis, dk)
	}

	// 5. Ping0 IDC机房IP / 35% with usecount="1-10" does NOT fail ApplyPing0 when Evaluate already passed.
	htmlResp = `<a href="/ping/106.72.100.10"></a>
		<div class="line line-iptype"><span class="label">IDC机房IP</span></div>
		<div class="line line-nativeip"><span class="label">广播 IP</span></div>
		<div class="riskitem riskcurrent"><span class="value">35%</span></div>
		<div usecount="1-10"></div>`
	p0Attrs, dk := c.Ping0Diag(ctx, ip)
	if dk != DiagOK || p0Attrs == nil || !p0Attrs.Datacenter || !p0Attrs.Broadcast || *p0Attrs.RiskScore != 35 {
		t.Fatalf("attrs=%+v dk=%s", p0Attrs, dk)
	}
	vAttrs := ApplyPing0(shCleanVerdict(ip), p0Attrs)
	if !vAttrs.Pass {
		t.Fatalf("only SharedUpper > 10 should veto in ApplyPing0, got %+v", vAttrs)
	}
}

func containsReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if r == want {
			return true
		}
	}
	return false
}
