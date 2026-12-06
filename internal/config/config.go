// Package config 从环境变量读取运行时配置。
//
// 全部走环境变量而不是配置文件：容器里更好注入，也避免把密钥写进仓库。
package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
)

// KEKSource 表示主密钥的来源，启动日志据此决定要不要提醒备份。
type KEKSource string

const (
	// KEKSourceEnv 表示密钥来自 CTX_KEK，由部署者显式提供。
	KEKSourceEnv KEKSource = "env"
	// KEKSourceFile 表示密钥来自 CTX_KEK_FILE。
	KEKSourceFile KEKSource = "file"
	// KEKSourceGenerated 表示这是首次启动自动生成并写入 CTX_KEK_FILE 的新密钥。
	KEKSourceGenerated KEKSource = "generated"
)

// Config 是服务端的全部可调参数。
type Config struct {
	Addr        string        // 监听地址，默认 127.0.0.1:8787
	DatabaseURL string        // Postgres DSN，或 sqlite:///<path>
	BlobDir     string        // 密文文件目录
	KEK         []byte        // 服务端主密钥
	KEKSource   KEKSource     // 主密钥来自哪里
	KEKFile     string        // CTX_KEK_FILE 的实际路径（使用/生成时）
	PublicURL   string        // 对外地址，用于拼签名 URL
	MaxInline   int64         // 超过这个体积走 blob 而不是内联
	MaxUpload   int64         // 单条上限
	TTL         time.Duration // transient 的生命周期
	LinkTTL     time.Duration // 签名 URL 有效期
}

// Load 读取并校验配置。任何关键项缺失都直接报错，
// 不做"悄悄用默认值"的处理——那类默认值上线后往往变成事故。
func Load() (Config, error) {
	c := Config{
		Addr:        env("CTX_ADDR", "127.0.0.1:8787"),
		DatabaseURL: env("CTX_DATABASE_URL", ""),
		BlobDir:     env("CTX_BLOB_DIR", "./data/blobs"),
		PublicURL:   strings.TrimRight(env("CTX_PUBLIC_URL", "http://127.0.0.1:8787"), "/"),
		TTL:         time.Duration(envInt("CTX_TTL_HOURS", 168)) * time.Hour,
		MaxInline:   int64(envInt("CTX_MAX_INLINE_KB", 256)) * 1024,
		MaxUpload:   int64(envInt("CTX_MAX_UPLOAD_MB", 50)) * 1024 * 1024,
		LinkTTL:     5 * time.Minute,
	}

	// 两种数据库二选一：
	//   CTX_DATABASE_URL=postgres://...   多租户/多进程
	//   CTX_SQLITE_PATH=./data/qclip.db   个人/单机
	// 也允许直接写 CTX_DATABASE_URL=sqlite:///path。
	sqlitePath := strings.TrimSpace(env("CTX_SQLITE_PATH", ""))
	if c.DatabaseURL != "" && sqlitePath != "" {
		return Config{}, fmt.Errorf("config: set either CTX_DATABASE_URL or CTX_SQLITE_PATH, not both")
	}
	if c.DatabaseURL == "" && sqlitePath != "" {
		c.DatabaseURL = "sqlite://" + sqlitePath
	}
	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("config: CTX_DATABASE_URL or CTX_SQLITE_PATH is required")
	}

	kek, source, err := loadKEK()
	if err != nil {
		return Config{}, err
	}
	c.KEK = kek
	c.KEKSource = source
	c.KEKFile = os.Getenv("CTX_KEK_FILE")

	if c.MaxUpload < c.MaxInline {
		return Config{}, fmt.Errorf("config: CTX_MAX_UPLOAD_MB must be >= CTX_MAX_INLINE_KB")
	}
	return c, nil
}

// loadKEK 按优先级解析主密钥：
//
//  1. CTX_KEK（显式配置，最高优先级）
//  2. CTX_KEK_FILE 指向的文件（容器里由数据卷提供）
//  3. 文件不存在且 CTX_KEK_AUTOGEN 为真时，生成一把并写入该文件
//
// 自动生成只对容器/首次部署有意义：它让 `docker compose up -d` 不需要
// 任何手工步骤就能启动。但密钥一旦丢失，所有密文都解不开，所以调用方
// 必须在 KEKSource 为 generated 时明确提醒备份。
func loadKEK() ([]byte, KEKSource, error) {
	if raw := os.Getenv("CTX_KEK"); raw != "" {
		key, err := envelope.ParseKey(raw)
		if err != nil {
			return nil, "", fmt.Errorf("config: CTX_KEK: %w", err)
		}
		return key, KEKSourceEnv, nil
	}

	path := os.Getenv("CTX_KEK_FILE")
	if path == "" {
		return nil, "", fmt.Errorf(
			"config: CTX_KEK is required (32 bytes, hex or base64); " +
				"container deployments can instead set CTX_KEK_FILE and CTX_KEK_AUTOGEN=1")
	}

	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		key, perr := envelope.ParseKey(strings.TrimSpace(string(raw)))
		if perr != nil {
			return nil, "", fmt.Errorf("config: CTX_KEK_FILE %s: %w", path, perr)
		}
		return key, KEKSourceFile, nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil, "", fmt.Errorf("config: read CTX_KEK_FILE %s: %w", path, err)
	}

	if !envBool("CTX_KEK_AUTOGEN") {
		return nil, "", fmt.Errorf(
			"config: CTX_KEK_FILE %s does not exist; set CTX_KEK_AUTOGEN=1 to generate a new master key there", path)
	}

	key, err := generateKEKFile(path)
	if err != nil {
		return nil, "", err
	}
	return key, KEKSourceGenerated, nil
}

// generateKEKFile 生成 32 字节密钥并以 0600 写入 path。
// 用 O_EXCL 而不是先 stat 再写：两个进程同时首次启动时只有一个能创建成功，
// 另一个改成读取已经写好的文件，避免各自生成一把导致数据互相打不开。
func generateKEKFile(path string) ([]byte, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("config: create KEK directory %s: %w", dir, err)
		}
	}

	key, err := envelope.NewKey()
	if err != nil {
		return nil, fmt.Errorf("config: generate master key: %w", err)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return readKEKFile(path)
		}
		return nil, fmt.Errorf("config: create CTX_KEK_FILE %s: %w", path, err)
	}

	writeErr := func() error {
		if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
			return err
		}
		return f.Sync()
	}()
	if cerr := f.Close(); cerr != nil && writeErr == nil {
		writeErr = cerr
	}
	if writeErr != nil {
		// 半截文件比没有文件更糟：下次启动会报"无法解析"而不是重新生成。
		_ = os.Remove(path)
		return nil, fmt.Errorf("config: write CTX_KEK_FILE %s: %w", path, writeErr)
	}
	return key, nil
}

func readKEKFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read CTX_KEK_FILE %s: %w", path, err)
	}
	key, err := envelope.ParseKey(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("config: CTX_KEK_FILE %s: %w", path, err)
	}
	return key, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string) bool {
	v := os.Getenv(key)
	if v == "" {
		return false
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false
	}
	return b
}

func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return n
}
