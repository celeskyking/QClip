package mcpbridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeBaseURL(t *testing.T) {
	cases := map[string]string{
		"https://clip.example.com":      "https://clip.example.com",
		"https://clip.example.com/":     "https://clip.example.com",
		"https://clip.example.com/mcp":  "https://clip.example.com",
		"https://clip.example.com/mcp/": "https://clip.example.com",
		"http://127.0.0.1:8787":         "http://127.0.0.1:8787",
		"http://127.0.0.1:8787/sub/":    "http://127.0.0.1:8787/sub",
	}
	for in, want := range cases {
		got, err := NormalizeBaseURL(in)
		if err != nil {
			t.Errorf("NormalizeBaseURL(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeBaseURL(%q) = %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"", "clip.example.com", "ftp://x", "https://", "https://u:p@x", "https://x/?a=1", "https://x/#f"} {
		if _, err := NormalizeBaseURL(bad); err == nil {
			t.Errorf("NormalizeBaseURL(%q) should fail", bad)
		}
	}
}

func TestServeForwardsRequestsAndNotifications(t *testing.T) {
	var auth string
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/mcp" {
			t.Errorf("path = %q", r.URL.Path)
		}
		auth = r.Header.Get("Authorization")
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		// 故意用多行输出，桥应该压成一行。
		w.Header().Set("Content-Type", "application/json")
		if req.Method == "ping" {
			_, _ = w.Write([]byte("{\n  \"jsonrpc\": \"2.0\",\n  \"id\": " + string(req.ID) + ",\n  \"result\": {}\n}\n"))
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{"tools":[]}}` + "\n"))
	}))
	defer srv.Close()

	in := strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		"",
	}, "\n"))
	var out bytes.Buffer
	if err := Serve(in, &out, Config{URL: srv.URL, Token: "tok_123"}); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if auth != "Bearer tok_123" {
		t.Fatalf("Authorization = %q", auth)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d output lines, want 2: %q", len(lines), out.String())
	}
	for _, line := range lines {
		if strings.Count(line, "\n") != 0 {
			t.Fatalf("output line contains newline: %q", line)
		}
		if !json.Valid([]byte(line)) {
			t.Fatalf("output is not JSON: %q", line)
		}
	}
	if !strings.Contains(lines[0], `"id":1`) || !strings.Contains(lines[1], `"id":2`) {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestServeTurnsHTTPErrorIntoRPCError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
	}))
	defer srv.Close()

	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":"abc","method":"tools/list"}`)
	if err := Serve(in, &out, Config{URL: srv.URL, Token: "bad"}); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	line := strings.TrimSpace(out.String())
	if !json.Valid([]byte(line)) {
		t.Fatalf("output is not JSON: %q", line)
	}
	if !strings.Contains(line, `"id":"abc"`) || !strings.Contains(line, "401") || !strings.Contains(line, "qclip mcp login") {
		t.Fatalf("unexpected error response: %q", line)
	}
}

func TestServeTransportErrorBecomesRPCError(t *testing.T) {
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"ping"}`)
	if err := Serve(in, &out, Config{URL: "http://127.0.0.1:1", Token: "tok"}); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if !strings.Contains(out.String(), `"id":7`) || !strings.Contains(out.String(), "qclip bridge") {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestServeRequiresToken(t *testing.T) {
	if err := Serve(strings.NewReader(""), &bytes.Buffer{}, Config{URL: "https://x.test"}); err == nil {
		t.Fatal("Serve without token should fail")
	}
}
