package daemon

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// Start must bind, persist the configured token, answer health with it, and
// stop cleanly. This is the exact path the Android JNI bridge uses.
func TestStartServeStop(t *testing.T) {
	// Pick a free loopback port, then hand it to Start.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	h, err := Start(Options{Addr: addr, DataDir: t.TempDir(), Token: "test-token-123"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if h.Token() != "test-token-123" {
		t.Fatalf("token = %q, want configured token", h.Token())
	}

	client := &http.Client{Timeout: 5 * time.Second}
	healthURL := fmt.Sprintf("http://%s/api/v1/health", addr)
	var lastErr error
	ok := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		req, _ := http.NewRequest(http.MethodGet, healthURL, nil)
		req.Header.Set("Authorization", "Bearer test-token-123")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			ok = true
			_ = body
			break
		}
		lastErr = fmt.Errorf("health status %d: %s", resp.StatusCode, body)
		time.Sleep(100 * time.Millisecond)
	}
	if !ok {
		t.Fatalf("health never OK: %v", lastErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := h.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	// Second stop must be a no-op (idempotent).
	if err := h.Stop(ctx); err != nil {
		t.Fatalf("second stop: %v", err)
	}
}
