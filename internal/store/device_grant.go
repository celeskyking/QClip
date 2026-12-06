package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
	"github.com/sky/cloud-clipdaboard/internal/id"
	"github.com/sky/cloud-clipdaboard/internal/model"
)

var (
	// ErrGrantPending 表示设备码还没在网页上被批准。
	ErrGrantPending = errors.New("store: device grant pending")
	// ErrGrantExpired 表示设备码已过期。
	ErrGrantExpired = errors.New("store: device grant expired")
	// ErrGrantUsed 表示设备码已经换过令牌，不能重复使用。
	ErrGrantUsed = errors.New("store: device grant used")
)

// ClaimedDevice 是设备码换到的令牌与设备信息。
type ClaimedDevice struct {
	Device   model.Device
	TenantID string
	Token    string
}

// CreateDeviceGrant 保存一次设备授权请求。user_code 是用户在网页上输入的
// 短码（去掉连字符）；deviceCodeHash 只存哈希，明文只在 App 手里。
func (s *Store) CreateDeviceGrant(ctx context.Context, name, platform, userCode, deviceCodeHash string, expiresAt time.Time) error {
	tag, err := s.db.Exec(ctx, `
		insert into device_grants (id, device_code_hash, user_code, name, platform, expires_at)
		values ($1, $2, $3, $4, $5, $6)
		on conflict do nothing`,
		id.New(), deviceCodeHash, userCode, name, platform, expiresAt)
	if err != nil {
		return fmt.Errorf("store: create device grant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return nil
}

// ApproveDeviceGrant 把某个设备码绑定到当前账号。返回设备名方便审计。
func (s *Store) ApproveDeviceGrant(ctx context.Context, tenantID, userCode string) (string, error) {
	var name string
	err := s.db.QueryRow(ctx, `
		update device_grants
		   set tenant_id = $1, approved_at = now()
		 where user_code = $2
		   and approved_at is null
		   and consumed_at is null
		   and expires_at > now()
		returning name`, tenantID, userCode).Scan(&name)
	if errors.Is(err, errNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: approve device grant: %w", err)
	}
	return name, nil
}

// ClaimDeviceGrant 在设备码被批准后换取一枚完整权限的设备令牌。
// 用条件 UPDATE + consumed_at 保证同一个 device_code 只能换一次。
func (s *Store) ClaimDeviceGrant(ctx context.Context, deviceCodeHash string) (ClaimedDevice, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return ClaimedDevice{}, fmt.Errorf("store: claim device grant: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		grantID    string
		name       string
		platform   string
		tenantID   sql.NullString
		approvedAt nullTime
		consumedAt nullTime
		expiresAt  time.Time
	)
	// 不用 FOR UPDATE：SQLite 不支持；Postgres 的并发由下面的条件 UPDATE 兜住。
	err = tx.QueryRow(ctx, `
		select id, name, platform, tenant_id, approved_at, consumed_at, expires_at
		  from device_grants
		 where device_code_hash = $1`, deviceCodeHash).
		Scan(&grantID, &name, &platform, &tenantID, &approvedAt, &consumedAt, &expiresAt)
	if errors.Is(err, errNoRows) {
		return ClaimedDevice{}, ErrNotFound
	}
	if err != nil {
		return ClaimedDevice{}, fmt.Errorf("store: claim device grant: %w", err)
	}
	if consumedAt.Valid {
		return ClaimedDevice{}, ErrGrantUsed
	}
	if time.Now().After(expiresAt) {
		return ClaimedDevice{}, ErrGrantExpired
	}
	if !approvedAt.Valid || !tenantID.Valid {
		return ClaimedDevice{}, ErrGrantPending
	}

	// 原子消费：两个并发请求里只有一个能把 consumed_at 从 null 改掉。
	res, err := tx.Exec(ctx,
		`update device_grants set consumed_at = now()
		  where id = $1 and consumed_at is null`, grantID)
	if err != nil {
		return ClaimedDevice{}, fmt.Errorf("store: claim device grant: consume: %w", err)
	}
	if res.RowsAffected() == 0 {
		return ClaimedDevice{}, ErrGrantUsed
	}

	token, err := envelope.NewToken()
	if err != nil {
		return ClaimedDevice{}, err
	}
	deviceID := id.New()
	if _, err := tx.Exec(ctx, `
		insert into devices (id, tenant_id, name, platform, token_hash)
		values ($1, $2, $3, $4, $5)`,
		deviceID, tenantID.String, name, platform, envelope.HashToken(token)); err != nil {
		return ClaimedDevice{}, fmt.Errorf("store: claim device grant: insert device: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ClaimedDevice{}, fmt.Errorf("store: claim device grant: commit: %w", err)
	}

	return ClaimedDevice{
		Device: model.Device{
			ID:        deviceID,
			Name:      name,
			Platform:  platform,
			Scopes:    []string{"read:self", "write:self"},
			CreatedAt: time.Now(),
		},
		TenantID: tenantID.String,
		Token:    token,
	}, nil
}

// CleanupDeviceGrants 删除过期或已被消费一段时间的设备授权记录。
func (s *Store) CleanupDeviceGrants(ctx context.Context) (int, error) {
	dayAgo := time.Now().Add(-24 * time.Hour)
	hourAgo := time.Now().Add(-time.Hour)
	tag, err := s.db.Exec(ctx, `
		delete from device_grants
		 where expires_at < $1
		    or (consumed_at is not null and consumed_at < $2)`, dayAgo, hourAgo)
	if err != nil {
		return 0, fmt.Errorf("store: cleanup device grants: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
