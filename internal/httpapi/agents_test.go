package httpapi

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
)

func TestReadOnlyRequest(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodGet, "/v1/items", true},
		{http.MethodHead, "/v1/items", true},
		{http.MethodOptions, "/v1/items", true},
		{http.MethodPost, "/mcp", true},
		{http.MethodPost, "/v1/auth/logout", true},
		{http.MethodPost, "/v1/items", false},
		{http.MethodDelete, "/v1/items/x", false},
		{http.MethodPost, "/v1/agent-targets/trae/connect", false},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.path, nil)
		if got := readOnlyRequest(r); got != c.want {
			t.Errorf("readOnlyRequest(%s %s) = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}

func TestNormalizeAgentOS(t *testing.T) {
	cases := map[string]string{
		"darwin":  "darwin",
		"mac":     "darwin",
		"MacOS":   "darwin",
		"win32":   "windows",
		"Windows": "windows",
		"linux":   "linux",
		"plan9":   runtime.GOOS,
		"":        runtime.GOOS,
	}
	for in, want := range cases {
		if got := normalizeAgentOS(in); got != want {
			t.Errorf("normalizeAgentOS(%q) = %q, want %q", in, got, want)
		}
	}
}
