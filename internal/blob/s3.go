package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/sky/cloud-clipdaboard/internal/id"
)

// S3 是 S3 兼容对象存储实现。
//
// 兼容 AWS S3、Cloudflare R2、MinIO、阿里 OSS（S3 兼容端点）；
// 火山 TOS 的 S3 兼容性有限，若签名不通过需要单独适配 TOS4。
type S3 struct {
	client *minio.Client
	bucket string
	region string
}

// S3Config 是构造 S3 实现所需的全部参数。
type S3Config struct {
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	UseSSL    bool
	PathStyle bool
}

// NewS3 建立客户端。此时不访问网络，便于启动阶段先构造、后探活。
func NewS3(cfg S3Config) (*S3, error) {
	if cfg.Endpoint == "" || cfg.Bucket == "" {
		return nil, fmt.Errorf("blob: s3 endpoint and bucket are required")
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	client, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.UseSSL,
		Region: cfg.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("blob: s3 client: %w", err)
	}
	return &S3{client: client, bucket: cfg.Bucket, region: cfg.Region}, nil
}

// Kind 返回实现名。
func (s *S3) Kind() string { return "s3:" + s.bucket }

// HealthCheck 在启动时确认桶可访问；失败只报告，不阻塞服务启动
// （检索与时间线不依赖对象存储即可用，只是上传会失败）。
func (s *S3) HealthCheck(ctx context.Context) error {
	ok, err := s.client.BucketExists(ctx, s.bucket)
	if err != nil {
		return fmt.Errorf("blob: s3 bucket check: %w", err)
	}
	if !ok {
		return fmt.Errorf("blob: bucket %q does not exist", s.bucket)
	}
	return nil
}

// Put 先落到本地临时文件（顺便算 sha256、卡上限），再上传——
// 这样可以给对象存储一个准确的长度，避免未知长度导致的分片开销。
func (s *S3) Put(ctx context.Context, tenantID string, r io.Reader, max int64) (string, int64, string, error) {
	if tenantID == "" {
		return "", 0, "", fmt.Errorf("blob: empty tenant")
	}
	key := fmt.Sprintf("tenants/%s/%s", tenantID, id.New())

	tmp, err := os.CreateTemp("", "ctx-upload-*")
	if err != nil {
		return "", 0, "", fmt.Errorf("blob: temp file: %w", err)
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()

	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, max+1))
	if err != nil {
		return "", 0, "", fmt.Errorf("blob: spool: %w", err)
	}
	if n > max {
		return "", 0, "", ErrTooLarge
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return "", 0, "", fmt.Errorf("blob: seek: %w", err)
	}

	_, err = s.client.PutObject(ctx, s.bucket, key, tmp, n, minio.PutObjectOptions{
		ContentType: "application/octet-stream",
	})
	if err != nil {
		return "", 0, "", fmt.Errorf("blob: s3 put: %w", err)
	}
	return key, n, hex.EncodeToString(hasher.Sum(nil)), nil
}

// Read 读出整个对象（调用方已按条目大小限制过）。
func (s *S3) Read(ctx context.Context, key string) ([]byte, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("blob: s3 get: %w", err)
	}
	defer obj.Close()

	data, err := io.ReadAll(obj)
	if err != nil {
		return nil, fmt.Errorf("blob: s3 read: %w", err)
	}
	return data, nil
}

// Delete 删除对象，不存在视为成功。
func (s *S3) Delete(ctx context.Context, key string) error {
	err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
	if err != nil {
		return fmt.Errorf("blob: s3 delete: %w", err)
	}
	return nil
}

// Head 返回对象大小。
func (s *S3) Head(ctx context.Context, key string) (int64, error) {
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, fmt.Errorf("blob: s3 stat: %w", err)
	}
	return info.Size, nil
}

// PresignPut 生成预签名 PUT 地址，让客户端加密后直接传到对象存储。
func (s *S3) PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error) {
	u, err := s.client.PresignedPutObject(ctx, s.bucket, key, ttl)
	if err != nil {
		return "", fmt.Errorf("blob: presign: %w", err)
	}
	return u.String(), nil
}
