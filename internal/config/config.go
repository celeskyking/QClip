// Package config 从环境变量读取运行时配置。
//
// 全部走环境变量而不是配置文件：容器里更好注入，也避免把密钥写进仓库。
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
)

// Config 是 ctxd 的全部可调参数。
type Config struct {
	Addr        string        // 监听地址，默认 127.0.0.1:8787
	DatabaseURL string        // Postgres DSN
	BlobDir     string        // 密文文件目录
	KEK         []byte        // 服务端主密钥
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

	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("config: CTX_DATABASE_URL is required")
	}

	kekRaw := env("CTX_KEK", "")
	if kekRaw == "" {
		return Config{}, fmt.Errorf("config: CTX_KEK is required (32 bytes, hex or base64)")
	}
	kek, err := envelope.ParseKey(kekRaw)
	if err != nil {
		return Config{}, fmt.Errorf("config: CTX_KEK: %w", err)
	}
	c.KEK = kek

	if c.MaxUpload < c.MaxInline {
		return Config{}, fmt.Errorf("config: CTX_MAX_UPLOAD_MB must be >= CTX_MAX_INLINE_KB")
	}
	return c, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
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
