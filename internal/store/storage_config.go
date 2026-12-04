package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
)

// StorageConfig 是对外可见的存储配置（不含密钥明文）。
type StorageConfig struct {
	Provider     string    `json:"provider"`
	Endpoint     string    `json:"endpoint"`
	Region       string    `json:"region"`
	Bucket       string    `json:"bucket"`
	UseSSL       bool      `json:"use_ssl"`
	PathStyle    bool      `json:"path_style"`
	HasAccessKey bool      `json:"has_access_key"`
	HasSecretKey bool      `json:"has_secret_key"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// StorageSecrets 只在保存时使用，读出来仅用于构造客户端。
type StorageSecrets struct {
	AccessKey string
	SecretKey string
}

var storageAAD = []byte("storage-config")

// GetStorageConfig 返回当前配置；没配置过时返回 provider=local。
func (s *Store) GetStorageConfig(ctx context.Context) (StorageConfig, StorageSecrets, error) {
	var (
		cfg       StorageConfig
		accessCT  []byte
		secretCT  []byte
		updatedAt time.Time
	)
	err := s.pool.QueryRow(ctx, `
		select provider, endpoint, region, bucket, access_key_ct, secret_key_ct,
		       use_ssl, path_style, updated_at
		  from storage_config where id = true`).
		Scan(&cfg.Provider, &cfg.Endpoint, &cfg.Region, &cfg.Bucket,
			&accessCT, &secretCT, &cfg.UseSSL, &cfg.PathStyle, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return StorageConfig{Provider: "local", UseSSL: true}, StorageSecrets{}, nil
	}
	if err != nil {
		return StorageConfig{}, StorageSecrets{}, fmt.Errorf("store: load storage config: %w", err)
	}
	cfg.UpdatedAt = updatedAt
	cfg.HasAccessKey = len(accessCT) > 0
	cfg.HasSecretKey = len(secretCT) > 0

	var secrets StorageSecrets
	if len(accessCT) > 0 {
		if plain, err := envelope.Open(s.kek, accessCT, storageAAD); err == nil {
			secrets.AccessKey = string(plain)
		}
	}
	if len(secretCT) > 0 {
		if plain, err := envelope.Open(s.kek, secretCT, storageAAD); err == nil {
			secrets.SecretKey = string(plain)
		}
	}
	return cfg, secrets, nil
}

// SaveStorageConfig 写入配置。密钥为空表示"沿用已保存的密钥"，
// 这样前端不用把密钥回填到表单里。
func (s *Store) SaveStorageConfig(ctx context.Context, cfg StorageConfig, secrets StorageSecrets) error {
	accessCT, err := s.sealSecret(ctx, secrets.AccessKey)
	if err != nil {
		return err
	}
	secretCT, err := s.sealSecret(ctx, secrets.SecretKey)
	if err != nil {
		return err
	}

	// 空密钥 = 不改动：直接沿用旧值。
	_, err = s.pool.Exec(ctx, `
		insert into storage_config (id, provider, endpoint, region, bucket,
		                            access_key_ct, secret_key_ct, use_ssl, path_style, updated_at)
		values (true, $1, $2, $3, $4, $5, $6, $7, $8, now())
		on conflict (id) do update set
		  provider = excluded.provider,
		  endpoint = excluded.endpoint,
		  region = excluded.region,
		  bucket = excluded.bucket,
		  access_key_ct = coalesce(excluded.access_key_ct, storage_config.access_key_ct),
		  secret_key_ct = coalesce(excluded.secret_key_ct, storage_config.secret_key_ct),
		  use_ssl = excluded.use_ssl,
		  path_style = excluded.path_style,
		  updated_at = now()`,
		cfg.Provider, cfg.Endpoint, cfg.Region, cfg.Bucket,
		accessCT, secretCT, cfg.UseSSL, cfg.PathStyle)
	if err != nil {
		return fmt.Errorf("store: save storage config: %w", err)
	}
	return nil
}

// ClearStorageConfig 回到本地存储。
func (s *Store) ClearStorageConfig(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `delete from storage_config where id = true`)
	if err != nil {
		return fmt.Errorf("store: clear storage config: %w", err)
	}
	return nil
}

func (s *Store) sealSecret(ctx context.Context, plain string) ([]byte, error) {
	if plain == "" {
		return nil, nil
	}
	return envelope.Seal(s.kek, []byte(plain), storageAAD)
}
