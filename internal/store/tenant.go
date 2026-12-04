package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// TenantForItem 只按 item id 反查租户。
//
// 全仓唯一一处不带 tenant_id 条件的查询，只允许在"签名已校验通过"的
// 下载路径上调用（见 httpapi.handleContent）。别处一律用 GetItem。
func (s *Store) TenantForItem(ctx context.Context, itemID string) (string, error) {
	var tenantID string
	err := s.pool.QueryRow(ctx,
		`select tenant_id from items where id = $1 and deleted_at is null`, itemID).Scan(&tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return tenantID, err
}

// DefaultTenant 返回第一个租户，供 CLI 签发令牌时使用。
// M1 引入多租户后这个方法会改成按 handle 查找。
func (s *Store) DefaultTenant(ctx context.Context) (string, error) {
	var tenantID string
	err := s.pool.QueryRow(ctx, `select id from tenants order by created_at limit 1`).Scan(&tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return tenantID, err
}
