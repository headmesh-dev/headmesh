package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/headmesh-dev/headmesh/sandbox/config"
)

const serviceHealthConfig = `
worker = "http://100.64.10.10:8080/readyz"
redirect = "http://100.64.10.10:8080/redirect"
`

func TestSandboxCanCheckOnlyApprovedPrivateServiceHealthRoutes(t *testing.T) {
	const tool = "private_service_status"
	f := newFixtureWithMode(t, config.ModeRegular, serviceHealthConfig)
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected upstream request: %s, authorization present %t", r.Method, r.Header.Get("Authorization") != "")
		}
		switch r.URL.Path {
		case "/readyz":
			_, _ = w.Write([]byte("private response"))
		case "/redirect":
			http.Redirect(w, r, "/unexpected", http.StatusFound)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	t.Cleanup(upstream.Close)
	transport := f.srv.serviceHealthClient.Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "100.64.10.10:8080" {
			t.Errorf("unexpected configured address %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}

	cs := f.connect(t, f.readToken, "2026-07-28")
	listed, res := call[serviceHealthResult](t, cs, tool, nil)
	if res.IsError || !slices.Equal(listed.Services, []string{"redirect", "worker"}) || upstreamCalls.Load() != 0 {
		t.Fatalf("discovery = %+v, %s", listed, errText(res))
	}
	_, res = call[serviceHealthResult](t, cs, tool, map[string]any{"service": "http://127.0.0.1/private"})
	if !res.IsError || upstreamCalls.Load() != 0 {
		t.Fatalf("unapproved URL made a request or was accepted: %+v", res)
	}
	ready, res := call[serviceHealthResult](t, cs, tool, map[string]any{"service": "worker"})
	if res.IsError || ready.Service != "worker" || ready.State != "ready" || ready.HTTPStatus != 200 ||
		strings.Contains(errText(res), "private response") {
		t.Fatalf("ready response = %+v, %s", ready, errText(res))
	}
	redirect, res := call[serviceHealthResult](t, cs, tool, map[string]any{"service": "redirect"})
	if res.IsError || redirect.State != "not_ready" || redirect.HTTPStatus != 302 || upstreamCalls.Load() != 2 {
		t.Fatalf("redirect response = %+v, %s, upstream calls %d", redirect, errText(res), upstreamCalls.Load())
	}
	log, err := os.ReadFile(filepath.Join(f.logs, "audit.jsonl"))
	if err != nil || strings.Count(string(log), `"tool":"`+tool+`"`) != 4 || strings.Contains(string(log), "127.0.0.1") {
		t.Fatalf("unexpected audit entries: %s, %v", log, err)
	}
}

func TestPrivateServiceHealthIsUnavailableInYOLO(t *testing.T) {
	f := newFixtureWithMode(t, config.ModeYOLO, serviceHealthConfig)
	cs := f.connect(t, f.readToken, "2026-07-28")
	result, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range result.Tools {
		if tool.Name == "private_service_status" {
			t.Fatal("YOLO advertised Regular's private service status tool")
		}
	}
}
