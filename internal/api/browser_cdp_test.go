package api

// Before a native `playwright attach`, the console proves the CDP address is a
// browser and not some other service. The operator's WSL setup publishes a
// loopback-only Chrome through the Windows host gateway, so the probe must read
// that endpoint exactly like Chrome answers it; a gateway on the same port used
// to pass validation, register as a browser, and fail only later with the
// gateway's own error.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckCDPEndpointAcceptsDevToolsVersion(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"Browser":"Chrome/158.0.8127.108","webSocketDebuggerUrl":"ws://127.0.0.1:9222/devtools/browser/x"}`)
	}))
	defer server.Close()
	for _, base := range []string{server.URL, server.URL + "/", server.URL + "/json/version", server.URL + "/json/version/"} {
		if err := checkCDPEndpoint(context.Background(), base); err != nil {
			t.Fatalf("%s: %v", base, err)
		}
	}
	for _, path := range paths {
		if path != "/json/version" {
			t.Fatalf("probe path = %q, want /json/version", path)
		}
	}
	// A WebSocket endpoint has no HTTP face to read; the attach is its probe.
	if err := checkCDPEndpoint(context.Background(), "ws://127.0.0.1:9222/devtools/browser/x"); err != nil {
		t.Fatal(err)
	}
}

func TestCheckCDPEndpointRejectsNonDevToolsServices(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"gateway", http.StatusUnauthorized, `{"error":{"message":"no API key was sent"}}`},
		{"html", http.StatusOK, `<html>ok</html>`},
		{"json without browser", http.StatusOK, `{"ok":true}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			err := checkCDPEndpoint(context.Background(), server.URL)
			if err == nil {
				t.Fatalf("accepted %s", tc.name)
			}
			if !strings.Contains(err.Error(), "CDP") {
				t.Fatalf("error does not name the CDP probe: %v", err)
			}
		})
	}
}

func TestCheckCDPEndpointReportsAnUnreachableAddress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL
	server.Close()
	err := checkCDPEndpoint(context.Background(), url)
	if err == nil || !strings.Contains(err.Error(), "不可达") {
		t.Fatalf("unreachable endpoint = %v", err)
	}
}
