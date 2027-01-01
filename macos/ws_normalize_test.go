package main

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestVLESSWSURLNormalized(t *testing.T) {
	link := "vless://e7674561-e4ad-4f95-9e4a-6615f8842ac9@guessable-turnpikes.cdn-content.com:443?type=ws&security=tls&path=%2Fws&host=guessable-turnpikes.cdn-content.com&sni=guessable-turnpikes.cdn-content.com&fp=chrome#Kansas%20City%20via%20CDN%201"
	parsed, err := parseSubscription([]byte(link), 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Proxies) == 0 {
		t.Fatal("no proxy")
	}
	p := parsed.Proxies[0]
	for k, v := range p.Fields {
		t.Logf("%s = %#v", k, v)
	}
	if _, ok := p.Fields["path"]; ok {
		t.Error("flat `path` survived; mihomo will ignore it")
	}
	if _, ok := p.Fields["host"]; ok {
		t.Error("flat `host` survived; mihomo will ignore it")
	}
	opts, ok := p.Fields["ws-opts"].(map[string]any)
	if !ok {
		t.Fatalf("ws-opts missing: %#v", p.Fields["ws-opts"])
	}
	if opts["path"] != "/ws" {
		t.Errorf("ws-opts.path = %#v", opts["path"])
	}
	h, _ := opts["headers"].(map[string]any)
	if h["Host"] != "guessable-turnpikes.cdn-content.com" {
		t.Errorf("ws-opts.headers.Host = %#v", h["Host"])
	}
}

// v2rayN-style vmess share link: VMess + WS + TLS, host/path as flat JSON keys.
// Before normalizeTransport ran for vmess, these stayed flat and mihomo ignored
// them (WebSocket upgrade never happened).
func TestVmessJSONWSURLNormalized(t *testing.T) {
	blob := map[string]any{
		"v": "2", "ps": "FI-DE-Hetzner_Online",
		"add": "tahgls2xpt.apps.bot-hosting.cloud", "port": "443",
		"id": "b363ebe7-cfad-44a7-b4b3-576114538cb7", "aid": "0", "scy": "auto",
		"net": "ws", "type": "none",
		"host": "tahgls2xpt.apps.bot-hosting.cloud", "path": "/vmess-argo?ed=2560",
		"tls": "tls", "sni": "tahgls2xpt.apps.bot-hosting.cloud", "alpn": "", "fp": "firefox",
	}
	raw, err := json.Marshal(blob)
	if err != nil {
		t.Fatal(err)
	}
	uri := "vmess://" + base64.StdEncoding.EncodeToString(raw)
	parsed, err := ParseSubscription([]byte(uri))
	if err != nil {
		t.Fatalf("ParseSubscription(vmess ws): %v", err)
	}
	if len(parsed.Proxies) != 1 {
		t.Fatalf("got %d proxies, want 1", len(parsed.Proxies))
	}
	p := parsed.Proxies[0]
	if p.Type != "vmess" {
		t.Fatalf("type = %q, want vmess", p.Type)
	}
	f := p.Fields
	for k, v := range f {
		t.Logf("%s = %#v", k, v)
	}
	if _, ok := f["path"]; ok {
		t.Error("flat `path` survived; mihomo will ignore it")
	}
	if _, ok := f["host"]; ok {
		t.Error("flat `host` survived; mihomo will ignore it")
	}
	opts, ok := f["ws-opts"].(map[string]any)
	if !ok {
		t.Fatalf("ws-opts missing: %#v", f["ws-opts"])
	}
	if opts["path"] != "/vmess-argo?ed=2560" {
		t.Errorf("ws-opts.path = %#v", opts["path"])
	}
	h, _ := opts["headers"].(map[string]any)
	if h["Host"] != "tahgls2xpt.apps.bot-hosting.cloud" {
		t.Errorf("ws-opts.headers.Host = %#v", h["Host"])
	}
	if f["network"] != "ws" {
		t.Errorf("network = %#v, want ws", f["network"])
	}
	if f["tls"] != true {
		t.Errorf("tls = %#v, want true", f["tls"])
	}
	if f["servername"] != "tahgls2xpt.apps.bot-hosting.cloud" {
		t.Errorf("servername = %#v", f["servername"])
	}
	if f["client-fingerprint"] != "firefox" {
		t.Errorf("client-fingerprint = %#v, want firefox", f["client-fingerprint"])
	}
	if f["uuid"] != "b363ebe7-cfad-44a7-b4b3-576114538cb7" {
		t.Errorf("uuid = %#v", f["uuid"])
	}
	if f["port"] != 443 {
		t.Errorf("port = %#v, want 443", f["port"])
	}
	if f["cipher"] != "auto" {
		t.Errorf("cipher = %#v, want auto", f["cipher"])
	}
	if f["alterId"] != 0 {
		t.Errorf("alterId = %#v, want 0", f["alterId"])
	}
}

