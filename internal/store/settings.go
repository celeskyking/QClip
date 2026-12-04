package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/sky/cloud-clipdaboard/internal/model"
)

// TenantSettings 返回影响"时间线遗忘"和成员管理的设置。
func (s *Store) TenantSettings(ctx context.Context, tenantID string) (ttlHours int, isOwner bool, err error) {
	err = s.pool.QueryRow(ctx,
		`select ttl_hours, is_owner from tenants where id = $1`, tenantID).
		Scan(&ttlHours, &isOwner)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, ErrNotFound
	}
	return ttlHours, isOwner, err
}

// SetTTL 调整该租户新捕获内容的保留时长。
//
// 只影响之后创建的条目：已经存在的条目保留各自的 expires_at，
// 否则一次设置变更会把整条时间线一起改写，那反而破坏"时间线"的语义。
func (s *Store) SetTTL(ctx context.Context, tenantID string, ttlHours int) error {
	if ttlHours < 1 {
		ttlHours = 1
	}
	if ttlHours > 24*90 {
		ttlHours = 24 * 90
	}
	tag, err := s.pool.Exec(ctx,
		`update tenants set ttl_hours = $1 where id = $2`, ttlHours, tenantID)
	if err != nil {
		return fmt.Errorf("store: set ttl: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateMember 由 owner 创建一个成员账号（已有密码哈希）。
func (s *Store) CreateMember(ctx context.Context, handle, passwordHash string) (model.TenantSummary, error) {
	tenantID, _, err := s.CreateTenant(ctx, handle, "web")
	if err != nil {
		return model.TenantSummary{}, err
	}
	if err := s.SetPassword(ctx, tenantID, passwordHash); err != nil {
		return model.TenantSummary{}, err
	}
	// 回读一次，保证 created_at / is_owner / ttl 都是库里的真实值。
	var out model.TenantSummary
	if err := s.pool.QueryRow(ctx,
		`select id, handle, ttl_hours, is_owner, created_at from tenants where id = $1`, tenantID).
		Scan(&out.ID, &out.Handle, &out.TtlHours, &out.IsOwner, &out.CreatedAt); err != nil {
		return model.TenantSummary{}, err
	}
	return out, nil
}

// ListTenants 返回全部成员，只给 owner 用。
func (s *Store) ListTenants(ctx context.Context) ([]model.TenantSummary, error) {
	rows, err := s.pool.Query(ctx, `
		select t.id, t.handle, t.ttl_hours, t.is_owner, t.created_at,
		       (select count(*) from items i where i.tenant_id = t.id and i.deleted_at is null)
		  from tenants t
		 order by t.created_at`)
	if err != nil {
		return nil, fmt.Errorf("store: list tenants: %w", err)
	}
	defer rows.Close()

	out := make([]model.TenantSummary, 0, 4)
	for rows.Next() {
		var t model.TenantSummary
		if err := rows.Scan(&t.ID, &t.Handle, &t.TtlHours, &t.IsOwner, &t.CreatedAt, &t.Items); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ShareTargets 返回可以共享给他的账号 handle（不含自己）。
//
// 只暴露 handle，不暴露条目数、最后活跃等任何其他信息：
// 共享需要知道"发给谁"，但不需要知道别人在干什么。
func (s *Store) ShareTargets(ctx context.Context, tenantID string) ([]string, error) {
	rows, err := s.pool.Query(ctx,
		`select handle from tenants where id <> $1 order by created_at`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: share targets: %w", err)
	}
	defer rows.Close()

	out := make([]string, 0, 8)
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
