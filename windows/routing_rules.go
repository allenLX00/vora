package main

import (
	"net/netip"
	"strings"
)

// Built-in domestic office & collaboration domains kept DIRECT in bypass mode
// so WeCom, WeChat, QQ, DingTalk, Feishu/Lark, and WPS never stall behind a
// chained overseas exit even when a subdomain is missing from geosite:cn.
var builtinDirectOfficeDomains = []string{
	// WeCom / WeChat
	"work.weixin.qq.com",
	"wework.qq.com",
	"weixin.qq.com",
	"wx.qq.com",
	"wechat.com",
	"qpic.cn",
	"qlogo.cn",
	"weixinbridge.com",
	"servicewechat.com",
	// QQ / Tencent
	"qq.com",
	"gtimg.cn",
	"gtimg.com",
	"tencent.com",
	"tencent-cloud.net",
	"myqcloud.com",
	"qcloud.com",
	// DingTalk / Alibaba office
	"dingtalk.com",
	"dingtalkapps.com",
	"alicdn.com",
	"aliyuncs.com",
	// Feishu / Lark
	"feishu.cn",
	"feishucdn.com",
	"feishu-pre.cn",
	"larkoffice.com",
	"larksuite.com",
	"bytedance.com",
	"bytecdn.cn",
	// WPS / Kingsoft
	"wps.cn",
	"wps.com",
	"kdocs.cn",
	"ksord.com",
	// Common CN cloud / dev / mail
	"163.com",
	"126.com",
	"netease.com",
	"sina.com.cn",
	"baidu.com",
	"bdstatic.com",
	"gitee.com",
}

// Built-in AI, Google Gemini, Antigravity, and developer service domains
// routed through the proxy when ProxyBuiltin is enabled (referenced from
// 21stware/bowel's service catalog).
var builtinProxyServiceDomains = []string{
	// Google Gemini & Antigravity
	"gemini.google.com",
	"generativelanguage.googleapis.com",
	"aistudio.google.com",
	"notebooklm.google.com",
	"bard.google.com",
	"gemini.google",
	"gemini.gstatic.com",
	"geminiweb-pa.clients.google.com",
	"geminiweb-pa.clients6.google.com",
	"ai.google.dev",
	"ai.studio",
	"makersuite.google.com",
	"generativeai.google",
	"alkalicore-pa.clients6.google.com",
	"alkalimakersuite-pa.clients6.google.com",
	"notebooklm.google",
	"notebook.google",
	"notebook.google.com",
	"notebooklm.googleapis.com",
	"notebooklm-pa.googleapis.com",
	"cloudcode-pa.googleapis.com",
	"daily-cloudcode-pa.googleapis.com",
	"cloudaicompanion.googleapis.com",
	"aicode.googleapis.com",
	"aida.googleapis.com",
	"aiplatform.googleapis.com",
	"appsgenaiserver-pa.clients.google.com",
	"appsgenaiserver-pa.clients6.google.com",
	"appsgenaiserver-pa.googleapis.com",
	"proactivebackend-pa.googleapis.com",
	"geller-pa.googleapis.com",
	"robinfrontend-pa.googleapis.com",
	"jules.google",
	"jules.google.com",
	"antigravity.google",
	"antigravity-unleash.goog",
	"antigravity.googleapis.com",
	"antigravity-pa.googleapis.com",
	"labs.google",
	"labs.google.com",
	"flow.google",
	"flow.google.com",
	"opal.google",
	"opal.google.com",
	"stitch.withgoogle.com",
	"aisandbox-pa.googleapis.com",
	"labstailwind.pa.googleapis.com",
	"deepmind.google",
	"deepmind.com",
	// Google core auth & APIs needed by Gemini / Antigravity / Chrome
	"google.com",
	"googleapis.com",
	"gstatic.com",
	"googleusercontent.com",
	"googlevideo.com",
	"gvt1.com",
	"gvt2.com",
	"ggpht.com",
	"youtu.be",
	"youtube.com",
	"ytimg.com",
	"accounts.google.com",
	"oauth2.googleapis.com",
	// OpenAI / ChatGPT
	"openai.com",
	"chatgpt.com",
	"oaistatic.com",
	"oaiusercontent.com",
	"sora.com",
	"chat.com",
	"openai.org",
	// Anthropic / Claude
	"anthropic.com",
	"claude.ai",
	"claude.com",
	"claudeusercontent.com",
	"claudemcpclient.com",
	"claudemcpcontent.com",
	"ant.dev",
	// Cursor / Copilot / Windsurf / other AI
	"cursor.com",
	"cursor.sh",
	"cursorapi.com",
	"cursor-cdn.com",
	"cursorvm.com",
	"githubcopilot.com",
	"copilot-proxy.githubusercontent.com",
	"windsurf.com",
	"codeium.com",
	"codeiumdata.com",
	"perplexity.ai",
	"x.ai",
	"grok.com",
	"huggingface.co",
	"openrouter.ai",
	// Developer platforms
	"github.com",
	"githubusercontent.com",
	"githubassets.com",
	"github.io",
	"ghcr.io",
	"npmjs.org",
	"npmjs.com",
	"docker.com",
	"docker.io",
	"pypi.org",
	"pythonhosted.org",
	"golang.org",
	"pkg.go.dev",
	"proxy.golang.org",
	"stackoverflow.com",
	"vercel.com",
	"vercel.app",
}

// internalDomainSuffixes are local/corporate network suffixes that must stay
// DIRECT and be resolved via the OS's own DNS rather than public/overseas DoH.
var internalDomainSuffixes = []string{
	"local",
	"lan",
	"home",
	"home.arpa",
	"localdomain",
	"intranet",
	"corp",
	"internal",
	"svc",
	"cluster",
	"docker",
	"ts.net",
}

// tunExcludeCIDRs are private/local address ranges kept outside TUN so local
// LAN, corporate intranet, and link-local traffic use the OS routing table.
var tunExcludeCIDRs = []string{
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"fc00::/7",
	"fe80::/10",
}

// formatCustomRule converts one user entry from DomainProxy / DomainDirect into
// a mihomo rule line targeting egress or DIRECT.
//
// Supported syntaxes:
//   - Bare domain suffix (default, backward compatible): "example.com" -> DOMAIN-SUFFIX,example.com,<target>
//   - Leading dot or wildcard: ".example.com" / "*.example.com" -> DOMAIN-SUFFIX,example.com,<target>
//   - Process shorthand: "app:Antigravity.exe" -> PROCESS-NAME,Antigravity.exe,<target>
//   - Keyword shorthand: "keyword:gemini" -> DOMAIN-KEYWORD,gemini,<target>
//   - Exact domain shorthand: "full:api.example.com" or "domain:api.example.com" -> DOMAIN,api.example.com,<target>
//   - IP / CIDR literal: "10.20.0.0/16" or "1.2.3.4" -> IP-CIDR(6),...,<target>,no-resolve
//   - Explicit mihomo prefix: "PROCESS-NAME,foo.exe", "DOMAIN,foo", "DOMAIN-SUFFIX,foo",
//     "DOMAIN-KEYWORD,foo", "IP-CIDR,1.2.3.0/24", "IP-CIDR6,::1/128", "GEOSITE,google", "GEOIP,CN"
func formatCustomRule(raw, target string) (rule string, isProcess bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	upper := strings.ToUpper(s)
	// Explicit mihomo rule prefix: TYPE,VALUE[,no-resolve]
	for _, prefix := range []string{
		"PROCESS-NAME,",
		"PROCESS-PATH,",
		"DOMAIN-SUFFIX,",
		"DOMAIN-KEYWORD,",
		"DOMAIN,",
		"IP-CIDR6,",
		"IP-CIDR,",
		"GEOSITE,",
		"GEOIP,",
	} {
		if strings.HasPrefix(upper, prefix) {
			rest := strings.TrimSpace(s[len(prefix):])
			if rest == "" {
				return "", false
			}
			noResolve := false
			if idx := strings.LastIndex(strings.ToLower(rest), ",no-resolve"); idx >= 0 && idx == len(rest)-len(",no-resolve") {
				noResolve = true
				rest = strings.TrimSpace(rest[:idx])
			}
			// Strip any trailing user-supplied target if already 3 parts (TYPE,VAL,TARGET)
			if comma := strings.IndexByte(rest, ','); comma >= 0 {
				rest = strings.TrimSpace(rest[:comma])
			}
			if rest == "" {
				return "", false
			}
			kind := strings.TrimSuffix(prefix, ",")
			proc := kind == "PROCESS-NAME" || kind == "PROCESS-PATH"
			if noResolve || ((kind == "IP-CIDR" || kind == "IP-CIDR6" || kind == "GEOIP") && !strings.Contains(rest, ",")) {
				if kind == "IP-CIDR" || kind == "IP-CIDR6" || kind == "GEOIP" {
					return kind + "," + rest + "," + target + ",no-resolve", false
				}
			}
			return kind + "," + rest + "," + target, proc
		}
	}
	// Shorthand prefixes: app:, proc:, keyword:, full:, domain:, geosite:
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "app:"):
		v := strings.TrimSpace(s[4:])
		if v == "" {
			return "", false
		}
		return "PROCESS-NAME," + v + "," + target, true
	case strings.HasPrefix(lower, "proc:"):
		v := strings.TrimSpace(s[5:])
		if v == "" {
			return "", false
		}
		return "PROCESS-NAME," + v + "," + target, true
	case strings.HasPrefix(lower, "keyword:"):
		v := strings.TrimSpace(s[8:])
		if v == "" {
			return "", false
		}
		return "DOMAIN-KEYWORD," + v + "," + target, false
	case strings.HasPrefix(lower, "full:"):
		v := strings.TrimSpace(s[5:])
		if v == "" {
			return "", false
		}
		return "DOMAIN," + v + "," + target, false
	case strings.HasPrefix(lower, "domain:"):
		v := strings.TrimSpace(s[7:])
		if v == "" {
			return "", false
		}
		return "DOMAIN," + v + "," + target, false
	case strings.HasPrefix(lower, "geosite:"):
		v := strings.TrimSpace(s[8:])
		if v == "" {
			return "", false
		}
		return "GEOSITE," + v + "," + target, false
	}
	// Bare IP or CIDR
	if p, err := netip.ParsePrefix(s); err == nil {
		if p.Addr().Is6() {
			return "IP-CIDR6," + p.String() + "," + target + ",no-resolve", false
		}
		return "IP-CIDR," + p.String() + "," + target + ",no-resolve", false
	}
	if a, err := netip.ParseAddr(s); err == nil {
		if a.Is6() {
			return "IP-CIDR6," + a.String() + "/128," + target + ",no-resolve", false
		}
		return "IP-CIDR," + a.String() + "/32," + target + ",no-resolve", false
	}
	// Default: domain suffix (strip optional leading *. or .)
	d := strings.TrimPrefix(s, "*.")
	d = strings.TrimPrefix(d, ".")
	d = strings.TrimSpace(d)
	if d == "" {
		return "", false
	}
	return "DOMAIN-SUFFIX," + d + "," + target, false
}

// customRuleDomainPattern returns a mihomo nameserver-policy key for a user
// rule when it matches a domain or domain suffix, or "" for non-domain rules.
func customRuleDomainPattern(raw string) string {
	rule, _ := formatCustomRule(raw, "DIRECT")
	if rule == "" {
		return ""
	}
	if rest, ok := strings.CutPrefix(rule, "DOMAIN-SUFFIX,"); ok {
		if d, _, ok := strings.Cut(rest, ","); ok && d != "" {
			return "+." + d
		}
	}
	if rest, ok := strings.CutPrefix(rule, "DOMAIN,"); ok {
		if d, _, ok := strings.Cut(rest, ","); ok && d != "" {
			return d
		}
	}
	return ""
}

// hasProcessRules reports whether the active routing mode will emit any
// PROCESS-NAME / PROCESS-PATH rule, so the renderer knows to switch
// find-process-mode from off to strict.
func hasProcessRules(o options) bool {
	if o.proxyMode == modeGlobal || o.proxyMode == modeDirect {
		return false
	}
	for _, raw := range o.domainProxy {
		if _, proc := formatCustomRule(raw, "WARP"); proc {
			return true
		}
	}
	if o.proxyMode != modeBlacklist {
		for _, raw := range o.domainDirect {
			if _, proc := formatCustomRule(raw, "DIRECT"); proc {
				return true
			}
		}
	}
	return false
}

// builtinProxyRules returns DOMAIN-SUFFIX rules for built-in AI / Gemini /
// Antigravity / developer services.
func builtinProxyRules(egress string) []string {
	out := make([]string, 0, len(builtinProxyServiceDomains))
	for _, d := range builtinProxyServiceDomains {
		out = append(out, "DOMAIN-SUFFIX,"+d+","+egress)
	}
	return out
}

// builtinDirectOfficeRules returns DOMAIN-SUFFIX rules for domestic office apps.
func builtinDirectOfficeRules() []string {
	out := make([]string, 0, len(builtinDirectOfficeDomains))
	for _, d := range builtinDirectOfficeDomains {
		out = append(out, "DOMAIN-SUFFIX,"+d+",DIRECT")
	}
	return out
}
