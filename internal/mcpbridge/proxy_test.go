package mcpbridge

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalProxyForwards(t *testing.T) {
	var gotAuth, gotBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}` + "\n"))
	}))
	defer upstream.Close()

	proxy, err := NewLocalProxy(Config{URL: upstream.URL, Token: "tok"})
	if err != nil {
		t.Fatalf("NewLocalProxy: %v", err)
	}
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	resp, err := http.Post(srv.URL+"/mcp", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d body=%s", resp.StatusCode, out)
	}
	if gotAuth != "Bearer tok" {
		t.Fatalf("upstream auth = %q", gotAuth)
	}
	if gotBody != body {
		t.Fatalf("upstream body = %q", gotBody)
	}
	if !json.Valid(out) {
		t.Fatalf("proxy response is not JSON: %q", out)
	}
}

func TestLocalProxyPassesUpstreamStatus(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer upstream.Close()

	proxy, _ := NewLocalProxy(Config{URL: upstream.URL, Token: "bad"})
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/mcp", "application/json", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "unauthorized") {
		t.Fatalf("body = %q", body)
	}
}

func TestLocalProxyRejectsWrongMethodAndPath(t *testing.T) {
	proxy, _ := NewLocalProxy(Config{URL: "https://clip.example.com", Token: "tok"})
	srv := httptest.NewServer(proxy)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp status = %d", resp.StatusCode)
	}

	resp, err = http.Post(srv.URL+"/other", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("POST /other status = %d", resp.StatusCode)
	}
}

func TestNewLocalProxyRequiresToken(t *testing.T) {
	if _, err := NewLocalProxy(Config{URL: "https://clip.example.com"}); err == nil {
		t.Fatal("NewLocalProxy without token should fail")
	}
}
