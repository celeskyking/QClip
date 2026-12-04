package blob

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// NewFromEnv 按 CTX_BLOB_PROVIDER 选择实现。
//
//	CTX_BLOB_PROVIDER=local（默认）| s3
//	CTX_BLOB_DIR=./data/blobs                     local 用
//	CTX_BLOB_S3_ENDPOINT=s3.amazonaws.com         s3 用（R2/MinIO/OSS 填各自端点）
//	CTX_BLOB_S3_REGION=us-east-1
//	CTX_BLOB_S3_BUCKET=ctx-inbox
//	CTX_BLOB_S3_ACCESS_KEY / CTX_BLOB_S3_SECRET_KEY
//	CTX_BLOB_S3_USE_SSL=true
//	CTX_BLOB_S3_PATH_STYLE=true（MinIO / 部分 R2 端点需要）
func NewFromEnv() (Storage, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("CTX_BLOB_PROVIDER")))
	switch provider {
	case "", "local":
		dir := os.Getenv("CTX_BLOB_DIR")
		if dir == "" {
			dir = "./data/blobs"
		}
		return NewLocal(dir)
	case "s3":
		cfg := S3Config{
			Endpoint:  os.Getenv("CTX_BLOB_S3_ENDPOINT"),
			Region:    os.Getenv("CTX_BLOB_S3_REGION"),
			Bucket:    os.Getenv("CTX_BLOB_S3_BUCKET"),
			AccessKey: os.Getenv("CTX_BLOB_S3_ACCESS_KEY"),
			SecretKey: os.Getenv("CTX_BLOB_S3_SECRET_KEY"),
			UseSSL:    envBool("CTX_BLOB_S3_USE_SSL", true),
			PathStyle: envBool("CTX_BLOB_S3_PATH_STYLE", false),
		}
		return NewS3(cfg)
	default:
		return nil, fmt.Errorf("blob: unknown provider %q", provider)
	}
}

func envBool(key string, def bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}
