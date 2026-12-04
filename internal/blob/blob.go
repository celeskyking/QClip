// Package blob 存放密文对象。
//
// 两种实现：本地目录（开发/单机）与 S3 兼容对象存储（生产）。
// 存进去的永远是密文——明文只在 ctxd 的内存里出现过。
package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/id"
)

// ErrTooLarge 表示上传超过配置上限。
var ErrTooLarge = errors.New("blob: payload exceeds limit")

// Storage 是密文仓的统一接口。
//
// 之所以定成接口：本地目录与 S3 的差异（尤其是预签名）必须被关在这一层里，
// 上层（store/httpapi）不该知道对象存在哪。
type Storage interface {
	// Put 写入一个对象，返回对象键、字节数与 sha256。
	Put(ctx context.Context, tenantID string, r io.Reader, max int64) (key string, n int64, sum string, err error)
	// Read 读出整个对象。调用方负责大小上限。
	Read(ctx context.Context, key string) ([]byte, error)
	// Delete 删除对象，不存在视为成功。
	Delete(ctx context.Context, key string) error
	// Head 返回对象大小，用于校验"客户端直传后是否真的传上去了"。
	Head(ctx context.Context, key string) (int64, error)
	// PresignPut 返回客户端可直接 PUT 的地址；不支持时返回 ErrPresignUnsupported。
	PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error)
	// Kind 用于日志与管理页展示。
	Kind() string
}

// ErrPresignUnsupported 表示该实现不支持客户端直传。
var ErrPresignUnsupported = errors.New("blob: presign not supported")

// Local 是本地目录实现。
type Local struct {
	dir string
}

// NewLocal 创建（或复用）目录。
func NewLocal(dir string) (*Local, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("blob: mkdir %s: %w", dir, err)
	}
	return &Local{dir: dir}, nil
}

// Put 把 r 写成一个新对象，返回对象键、字节数与 sha256。
// 键的形态固定为 tenants/<tenantID>/<uuid>，租户前缀是隔离的第一道保证，
// 后面的预签名 URL 和清理任务都依赖这个前缀。
func (s *Local) Put(ctx context.Context, tenantID string, r io.Reader, max int64) (key string, n int64, sum string, err error) {
	if tenantID == "" {
		return "", 0, "", errors.New("blob: empty tenant")
	}
	key = fmt.Sprintf("tenants/%s/%s", tenantID, id.New())
	path, err := s.resolve(key)
	if err != nil {
		return "", 0, "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", 0, "", fmt.Errorf("blob: mkdir: %w", err)
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return "", 0, "", fmt.Errorf("blob: create: %w", err)
	}

	hasher := sha256.New()
	// max+1 让"刚好超限"也能被检测到，而不是被 io.LimitReader 静默截断。
	written, copyErr := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(r, max+1))
	closeErr := f.Close()

	if copyErr != nil {
		_ = os.Remove(path)
		return "", 0, "", fmt.Errorf("blob: write: %w", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return "", 0, "", fmt.Errorf("blob: close: %w", closeErr)
	}
	if written > max {
		_ = os.Remove(path)
		return "", 0, "", ErrTooLarge
	}
	return key, written, hex.EncodeToString(hasher.Sum(nil)), nil
}

// Read 读出整个密文对象。M0 的 AES-GCM 需要完整缓冲区，
// 所以这里不做流式解密；上限 50MB，内存可接受。
func (s *Local) Read(ctx context.Context, key string) ([]byte, error) {
	path, err := s.resolve(key)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("blob: read: %w", err)
	}
	return b, nil
}

// Head 返回本地文件大小。
func (s *Local) Head(ctx context.Context, key string) (int64, error) {
	path, err := s.resolve(key)
	if err != nil {
		return 0, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("blob: stat: %w", err)
	}
	return fi.Size(), nil
}

// PresignPut 本地实现不支持直传：客户端走 /v1/blobs 由服务端落盘。
func (s *Local) PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return "", ErrPresignUnsupported
}

// Kind 返回实现名。
func (s *Local) Kind() string { return "local" }

// Delete 删除对象；不存在也算成功（幂等）。
func (s *Local) Delete(ctx context.Context, key string) error {
	path, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("blob: delete: %w", err)
	}
	return nil
}

// resolve 把对象键映射成绝对路径，并挡住路径穿越。
// 这里必须校验：键会来自 HTTP 请求，不能直接拼进文件系统。
func (s *Local) resolve(key string) (string, error) {
	if !strings.HasPrefix(key, "tenants/") {
		return "", fmt.Errorf("blob: key %q outside tenant namespace", key)
	}
	if strings.Contains(key, "..") || strings.ContainsAny(key, "\x00") {
		return "", fmt.Errorf("blob: illegal key %q", key)
	}
	path := filepath.Join(s.dir, filepath.FromSlash(key))
	rel, err := filepath.Rel(s.dir, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("blob: key %q escapes root", key)
	}
	return path, nil
}
