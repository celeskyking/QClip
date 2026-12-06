package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCatalogCoversSupportedClients(t *testing.T) {
	ids := map[string]bool{}
	for _, target := range Catalog() {
		ids[target.ID] = true
		if target.Name == "" || target.Transport == "" {
			t.Fatalf("target %q is missing required metadata", target.ID)
		}
	}
	for _, want := range []string{TargetClaude, TargetCodex, TargetDSH, TargetTrae, TargetPi, TargetCustom} {
		if !ids[want] {
			t.Errorf("catalog is missing %q", want)
		}
	}
}

func TestBuildEveryTarget(t *testing.T) {
	const (
		base  = "https://clip.example.com/"
		token = "tok_test_123"
	)
	for _, target := range Catalog() {
		conn, ok := Build(target.ID, base, token, "darwin")
		if !ok {
			t.Fatalf("Build(%q) failed", target.ID)
		}
		if conn.URL != "https://clip.example.com/mcp" {
			t.Errorf("%s URL = %q", target.ID, conn.URL)
		}
		if conn.Token != token {
			t.Errorf("%s token not returned", target.ID)
		}
		if len(conn.Steps) == 0 {
			t.Errorf("%s has no steps", target.ID)
		}
		if strings.TrimSpace(conn.Snippet) == "" {
			t.Errorf("%s has no snippet", target.ID)
		}
	}
}

func TestClaudeCode(t *testing.T) {
	conn, _ := Build(TargetClaude, "https://clip.example.com", "tok", "darwin")
	if !strings.Contains(conn.Steps[0].Code, "claude mcp add --transport http") {
		t.Fatalf("claude command = %q", conn.Steps[0].Code)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(conn.Snippet), &cfg); err != nil {
		t.Fatalf("snippet is not JSON: %v", err)
	}
	srv := cfg.MCPServers["qclip"]
	if srv.Type != "http" || srv.URL != "https://clip.example.com/mcp" {
		t.Fatalf("unexpected config: %+v", srv)
	}
	if srv.Headers["Authorization"] != "Bearer tok" {
		t.Fatalf("authorization header = %q", srv.Headers["Authorization"])
	}
}

func TestCodexUsesEnvVarNotInlineToken(t *testing.T) {
	conn, _ := Build(TargetCodex, "https://clip.example.com", "secret-token", "darwin")
	if strings.Contains(conn.Snippet, "secret-token") {
		t.Fatal("codex TOML must not contain the token inline")
	}
	if !strings.Contains(conn.Snippet, `bearer_token_env_var = "QCLIP_TOKEN"`) {
		t.Fatalf("codex TOML = %q", conn.Snippet)
	}
	if !strings.Contains(conn.Steps[1].Code, "codex mcp add qclip --url") {
		t.Fatalf("codex command = %q", conn.Steps[1].Code)
	}
}

func TestDSHProducesBundle(t *testing.T) {
	conn, _ := Build(TargetDSH, "https://clip.example.com", "secret-token", "linux")
	if len(conn.Files) != 2 {
		t.Fatalf("dsh files = %d, want 2", len(conn.Files))
	}
	for _, f := range conn.Files {
		if strings.Contains(f.Content, "secret-token") {
			t.Fatalf("%s must not contain the token", f.Path)
		}
	}
	if !strings.Contains(conn.Snippet, "process.env.QCLIP_TOKEN") {
		t.Fatalf("dsh yaml should read the token from env: %q", conn.Snippet)
	}
	var pkg map[string]any
	for _, f := range conn.Files {
		if f.Path == "package.json" {
			if err := json.Unmarshal([]byte(f.Content), &pkg); err != nil {
				t.Fatalf("dsh package.json is invalid: %v", err)
			}
		}
	}
	if pkg["name"] == nil {
		t.Fatal("dsh package.json has no name")
	}
}

func TestTraeConfig(t *testing.T) {
	conn, _ := Build(TargetTrae, "https://clip.example.com", "tok", "darwin")
	var cfg struct {
		MCPServers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
			Type    string            `json:"type"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(conn.Snippet), &cfg); err != nil {
		t.Fatalf("trae snippet is not JSON: %v", err)
	}
	srv := cfg.MCPServers["qclip"]
	if srv.URL != "https://clip.example.com/mcp" {
		t.Fatalf("trae url = %q", srv.URL)
	}
	if srv.Headers["Authorization"] != "Bearer tok" {
		t.Fatalf("trae authorization = %q", srv.Headers["Authorization"])
	}
	if srv.Type != "" {
		t.Fatalf("trae config should not set type, got %q", srv.Type)
	}
}

func TestPiUsesEnvVarInHeaders(t *testing.T) {
	conn, _ := Build(TargetPi, "https://clip.example.com", "secret-token", "darwin")
	if strings.Contains(conn.Snippet, "secret-token") {
		t.Fatal("pi mcp.json should reference ${QCLIP_TOKEN}, not the raw token")
	}
	if !strings.Contains(conn.Snippet, "Bearer ${QCLIP_TOKEN}") {
		t.Fatalf("pi snippet = %q", conn.Snippet)
	}
	if !strings.Contains(conn.Steps[1].Code, "--bearer-token-env-var QCLIP_TOKEN") {
		t.Fatalf("pi command = %q", conn.Steps[1].Code)
	}
}

func TestCustomConfig(t *testing.T) {
	conn, _ := Build(TargetCustom, "https://clip.example.com/", "tok", "windows")
	var cfg struct {
		MCPServers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(conn.Snippet), &cfg); err != nil {
		t.Fatalf("custom snippet is not JSON: %v", err)
	}
	if cfg.MCPServers["qclip"].URL != "https://clip.example.com/mcp" {
		t.Fatalf("url = %q", cfg.MCPServers["qclip"].URL)
	}
}

func TestBuildNormalizesMCPURL(t *testing.T) {
	for _, base := range []string{"https://clip.example.com", "https://clip.example.com/", "https://clip.example.com/mcp"} {
		conn, _ := Build(TargetCustom, base, "tok", "darwin")
		if conn.URL != "https://clip.example.com/mcp" {
			t.Errorf("Build(%q) URL = %q", base, conn.URL)
		}
	}
}

func TestBuildUnknownTarget(t *testing.T) {
	if _, ok := Build("nope", "https://x.test", "tok", "darwin"); ok {
		t.Fatal("Build should reject unknown targets")
	}
}

func TestValidateBaseURL(t *testing.T) {
	ok := []string{
		"http://127.0.0.1:8787",
		"https://clip.example.com",
		"https://clip.example.com/",
		"https://clip.example.com:8443",
	}
	for _, raw := range ok {
		got, err := ValidateBaseURL(raw)
		if err != nil {
			t.Errorf("ValidateBaseURL(%q) error: %v", raw, err)
			continue
		}
		if strings.HasSuffix(got, "/") {
			t.Errorf("ValidateBaseURL(%q) = %q, trailing slash not trimmed", raw, got)
		}
	}
	bad := []string{
		"",
		"clip.example.com",
		"ftp://clip.example.com",
		"https://",
		"https://user:pass@clip.example.com",
		"https://clip.example.com/?x=1",
		"https://clip.example.com/#frag",
		"https://clip.example.com/\nHeader: x",
	}
	for _, raw := range bad {
		if _, err := ValidateBaseURL(raw); err == nil {
			t.Errorf("ValidateBaseURL(%q) should fail", raw)
		}
	}
}

func TestBuildBridgeEveryTarget(t *testing.T) {
	for _, target := range Catalog() {
		conn, ok := BuildBridge(target.ID, "https://clip.example.com/", "darwin")
		if !ok {
			t.Fatalf("BuildBridge(%q) failed", target.ID)
		}
		if conn.Mode != "bridge" {
			t.Errorf("%s mode = %q", target.ID, conn.Mode)
		}
		if conn.Token != "" {
			t.Errorf("%s bridge config must not contain a token", target.ID)
		}
		if len(conn.Steps) == 0 || conn.Snippet == "" {
			t.Errorf("%s has empty bridge steps/snippet", target.ID)
		}
		if !strings.Contains(conn.Snippet, "qclip") && target.ID != TargetDSH {
			t.Errorf("%s bridge snippet = %q", target.ID, conn.Snippet)
		}
	}
}

func TestClaudeBridgeConfig(t *testing.T) {
	conn, _ := BuildBridge(TargetClaude, "https://clip.example.com", "darwin")
	var cfg struct {
		MCPServers map[string]struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(conn.Snippet), &cfg); err != nil {
		t.Fatalf("bridge snippet is not JSON: %v", err)
	}
	srv := cfg.MCPServers["qclip"]
	if srv.Command != "qclip" || len(srv.Args) != 2 || srv.Args[0] != "mcp" || srv.Args[1] != "serve" {
		t.Fatalf("unexpected bridge config: %+v", srv)
	}
	if !strings.Contains(conn.Steps[0].Code, "claude mcp add qclip -- qclip mcp serve") {
		t.Fatalf("claude command = %q", conn.Steps[0].Code)
	}
}

func TestCodexBridgeConfig(t *testing.T) {
	conn, _ := BuildBridge(TargetCodex, "https://clip.example.com", "linux")
	if !strings.Contains(conn.Snippet, `command = "qclip"`) || !strings.Contains(conn.Snippet, `args = ["mcp", "serve"]`) {
		t.Fatalf("codex bridge TOML = %q", conn.Snippet)
	}
}

func TestDSHBridgeConfig(t *testing.T) {
	conn, _ := BuildBridge(TargetDSH, "https://clip.example.com", "darwin")
	if !strings.Contains(conn.Snippet, "transport: stdio") || !strings.Contains(conn.Snippet, "command: qclip") {
		t.Fatalf("dsh bridge yaml = %q", conn.Snippet)
	}
	if len(conn.Files) != 2 {
		t.Fatalf("dsh bridge files = %d", len(conn.Files))
	}
}

func TestBuildLocalEveryTarget(t *testing.T) {
	for _, target := range Catalog() {
		conn, ok := BuildLocal(target.ID, "8788", "darwin")
		if !ok {
			t.Fatalf("BuildLocal(%q) failed", target.ID)
		}
		if conn.Mode != "app" || conn.Token != "" {
			t.Errorf("%s mode/token = %q/%q", target.ID, conn.Mode, conn.Token)
		}
		if !strings.Contains(conn.Snippet, "http://127.0.0.1:8788/mcp") && target.ID != TargetDSH {
			t.Errorf("%s local snippet = %q", target.ID, conn.Snippet)
		}
		if len(conn.Steps) == 0 {
			t.Errorf("%s has no steps", target.ID)
		}
	}
}

func TestClaudeLocalConfig(t *testing.T) {
	conn, _ := BuildLocal(TargetClaude, "8788", "darwin")
	if !strings.Contains(conn.Steps[0].Code, "claude mcp add --transport http qclip http://127.0.0.1:8788/mcp") {
		t.Fatalf("claude local command = %q", conn.Steps[0].Code)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(conn.Snippet), &cfg); err != nil {
		t.Fatalf("local snippet is not JSON: %v", err)
	}
	if cfg.MCPServers["qclip"].URL != "http://127.0.0.1:8788/mcp" {
		t.Fatalf("url = %q", cfg.MCPServers["qclip"].URL)
	}
}
