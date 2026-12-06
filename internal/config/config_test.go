package config

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
)

// keyHex 返回一把长度正确、内容固定的测试密钥。
func keyHex(b byte) string {
	raw := make([]byte, envelope.KeySize)
	for i := range raw {
		raw[i] = b
	}
	return hex.EncodeToString(raw)
}

// clearEnv 把所有相关变量恢复成"未设置"，避免本机环境干扰断言。
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"CTX_KEK", "CTX_KEK_FILE", "CTX_KEK_AUTOGEN", "CTX_DATABASE_URL", "CTX_SQLITE_PATH"} {
		t.Setenv(k, "")
	}
	t.Setenv("CTX_DATABASE_URL", "postgres://ctx@127.0.0.1:5432/ctx")
}

func TestLoadExplicitKEK(t *testing.T) {
	clearEnv(t)
	want := keyHex(0x11)
	t.Setenv("CTX_KEK", want)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.KEKSource != KEKSourceEnv {
		t.Fatalf("KEKSource = %q, want %q", cfg.KEKSource, KEKSourceEnv)
	}
	if got := hex.EncodeToString(cfg.KEK); got != want {
		t.Fatalf("KEK = %s, want %s", got, want)
	}
}

func TestLoadKEKFromFile(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "kek")
	want := keyHex(0x22)
	if err := os.WriteFile(path, []byte(want+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTX_KEK_FILE", path)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.KEKSource != KEKSourceFile {
		t.Fatalf("KEKSource = %q, want %q", cfg.KEKSource, KEKSourceFile)
	}
	if got := hex.EncodeToString(cfg.KEK); got != want {
		t.Fatalf("KEK = %s, want %s", got, want)
	}
}

func TestLoadExplicitKEKWinsOverFile(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "kek")
	if err := os.WriteFile(path, []byte(keyHex(0x33)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTX_KEK_FILE", path)
	t.Setenv("CTX_KEK", keyHex(0x44))

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.KEKSource != KEKSourceEnv {
		t.Fatalf("KEKSource = %q, want env", cfg.KEKSource)
	}
	if got := hex.EncodeToString(cfg.KEK); got != keyHex(0x44) {
		t.Fatalf("explicit CTX_KEK did not win: %s", got)
	}
}

func TestLoadKEKAutogen(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "nested", "kek")
	t.Setenv("CTX_KEK_FILE", path)
	t.Setenv("CTX_KEK_AUTOGEN", "1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.KEKSource != KEKSourceGenerated {
		t.Fatalf("KEKSource = %q, want %q", cfg.KEKSource, KEKSourceGenerated)
	}
	if len(cfg.KEK) != envelope.KeySize {
		t.Fatalf("generated key length = %d, want %d", len(cfg.KEK), envelope.KeySize)
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("key file not created: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("key file mode = %o, want 600", perm)
	}

	// 第二次启动必须读到同一把密钥，而不是重新生成。
	again, err := Load()
	if err != nil {
		t.Fatalf("second Load: %v", err)
	}
	if again.KEKSource != KEKSourceFile {
		t.Fatalf("second KEKSource = %q, want %q", again.KEKSource, KEKSourceFile)
	}
	if string(again.KEK) != string(cfg.KEK) {
		t.Fatal("second Load generated a different key")
	}
}

func TestLoadKEKAutogenDisabled(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "kek")
	t.Setenv("CTX_KEK_FILE", path) // 存在但文件不存在

	_, err := Load()
	if err == nil {
		t.Fatal("Load succeeded, want error")
	}
	if !strings.Contains(err.Error(), "CTX_KEK_AUTOGEN") {
		t.Fatalf("error %q should mention CTX_KEK_AUTOGEN", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("key file should not exist, stat err = %v", statErr)
	}
}

func TestLoadKEKFileInvalid(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "kek")
	if err := os.WriteFile(path, []byte("not-a-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTX_KEK_FILE", path)

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "CTX_KEK_FILE") {
		t.Fatalf("Load error = %v, want a CTX_KEK_FILE parse error", err)
	}
}

func TestLoadMissingKEK(t *testing.T) {
	clearEnv(t)

	_, err := Load()
	if err == nil {
		t.Fatal("Load succeeded without any key")
	}
	if !strings.Contains(err.Error(), "CTX_KEK") {
		t.Fatalf("error %q should mention CTX_KEK", err)
	}
}

func TestLoadInvalidExplicitKEK(t *testing.T) {
	clearEnv(t)
	t.Setenv("CTX_KEK", "short")

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "CTX_KEK") {
		t.Fatalf("Load error = %v, want a CTX_KEK parse error", err)
	}
}

func TestLoadRequiresDatabaseURL(t *testing.T) {
	clearEnv(t)
	t.Setenv("CTX_DATABASE_URL", "")
	t.Setenv("CTX_KEK", keyHex(0x55))

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "CTX_DATABASE_URL or CTX_SQLITE_PATH") {
		t.Fatalf("Load error = %v, want CTX_DATABASE_URL/CTX_SQLITE_PATH error", err)
	}
}

func TestLoadSQLitePath(t *testing.T) {
	clearEnv(t)
	t.Setenv("CTX_DATABASE_URL", "")
	t.Setenv("CTX_SQLITE_PATH", "./data/qclip.db")
	t.Setenv("CTX_KEK", keyHex(0x66))

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabaseURL != "sqlite://./data/qclip.db" {
		t.Fatalf("DatabaseURL = %q, want sqlite://./data/qclip.db", cfg.DatabaseURL)
	}
}

func TestLoadRejectsBothDatabases(t *testing.T) {
	clearEnv(t)
	t.Setenv("CTX_SQLITE_PATH", "./data/qclip.db")
	t.Setenv("CTX_KEK", keyHex(0x77))

	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("Load error = %v, want both-databases error", err)
	}
}

func TestEnvBool(t *testing.T) {
	for _, v := range []string{"1", "true", "TRUE", "t"} {
		t.Setenv("CTX_TEST_BOOL", v)
		if !envBool("CTX_TEST_BOOL") {
			t.Errorf("envBool(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"", "0", "false", "nope"} {
		t.Setenv("CTX_TEST_BOOL", v)
		if envBool("CTX_TEST_BOOL") {
			t.Errorf("envBool(%q) = true, want false", v)
		}
	}
}
