package localconfig

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoadRemove(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.json")
	t.Setenv("CTX_CONFIG", path)

	if _, err := Load(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Load before Save error = %v, want ErrNotConfigured", err)
	}

	got, err := Save(Config{URL: " https://clip.example.com ", Token: " tok_123 "})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got != path {
		t.Fatalf("Save path = %q, want %q", got, path)
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config mode = %o, want 600", perm)
	}
	if fi, err := os.Stat(filepath.Dir(path)); err == nil && fi.Mode().Perm() != 0o700 {
		t.Fatalf("config dir mode = %o, want 700", fi.Mode().Perm())
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.URL != "https://clip.example.com" || cfg.Token != "tok_123" {
		t.Fatalf("Load = %+v", cfg)
	}

	if _, err := Remove(); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := Load(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Load after Remove error = %v, want ErrNotConfigured", err)
	}
	if _, err := Remove(); err != nil {
		t.Fatalf("Remove missing: %v", err)
	}
}

func TestLoadRejectsBrokenConfig(t *testing.T) {
	cases := map[string]string{
		"not json":      `{`,
		"missing url":   `{"token":"tok"}`,
		"missing token": `{"url":"https://clip.example.com"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CTX_CONFIG", path)
			if _, err := Load(); err == nil {
				t.Fatal("Load succeeded, want error")
			}
		})
	}
}

func TestSaveRequiresURLAndToken(t *testing.T) {
	t.Setenv("CTX_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	if _, err := Save(Config{URL: "https://clip.example.com"}); err == nil {
		t.Fatal("Save without token should fail")
	}
	if _, err := Save(Config{Token: "tok"}); err == nil {
		t.Fatal("Save without url should fail")
	}
}
