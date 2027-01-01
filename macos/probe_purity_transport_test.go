package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/xhwarp/warp-client/internal/purity"
)

// The production probe client must send provider requests to the actual
// isolated loopback proxy port, even when the host is not resolvable locally.
func TestProbePurityTransportExplicitProxy(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Host != "provider.invalid" {
			t.Errorf("unexpected proxy target %s", r.URL.Host)
		}
		fmt.Fprint(w, `{"ip":"192.0.2.1","fraud_score":4}`)
	}))
	_, p, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	h := probePurityHTTPClient(port)
	defer h.CloseIdleConnections()
	c := purity.NewClient(h)
	c.FFraudBase = "http://provider.invalid/"
	v := c.FFraud(context.Background(), "192.0.2.1")
	if v == nil || *v != 4 || calls.Load() != 1 {
		server.Close()
		t.Fatalf("score=%v calls=%d", v, calls.Load())
	}
	h.CloseIdleConnections()
	server.Close()
	if v := c.FFraud(context.Background(), "192.0.2.1"); v != nil {
		t.Fatal("dead proxy reported a score")
	}
}
