package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sky/cloud-clipdaboard/internal/id"
	"github.com/sky/cloud-clipdaboard/internal/model"
)

// SetPassword 设置账号密码（传入的已经是哈希编码串）。
func (s *Store) SetPassword(ctx context.Context, tenantID, encoded string) error {
	tag, err := s.pool.Exec(ctx,
		`update tenants set password_hash = $1 where id = $2`, encoded, tenantID)
	if err != nil {
		return fmt.Errorf("store: set password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// PasswordByHandle 按 handle 取租户与密码哈希。
// 返回的哈希可能是空串，表示该账号还没设密码。
func (s *Store) PasswordByHandle(ctx context.Context, handle string) (tenantID, encoded string, err error) {
	err = s.pool.QueryRow(ctx,
		`select id, password_hash from tenants where handle = $1`, handle).
		Scan(&tenantID, &encoded)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return tenantID, encoded, err
}

// CreateSession 建立一条 Web 会话，返回过期时间。
func (s *Store) CreateSession(ctx context.Context, tenantID, idHash, userAgent, ip string, ttl time.Duration) (time.Time, error) {
	expires := time.Now().Add(ttl)
	_, err := s.pool.Exec(ctx, `
		insert into sessions (id, id_hash, tenant_id, user_agent, ip, expires_at)
		values ($1, $2, $3, $4, $5, $6)`,
		id.New(), idHash, tenantID, truncate(userAgent, 300), truncate(ip, 60), expires)
	if err != nil {
		return time.Time{}, fmt.Errorf("store: create session: %w", err)
	}
	return expires, nil
}

// SessionByHash 校验会话是否有效，并顺带刷新 last_seen_at。
func (s *Store) SessionByHash(ctx context.Context, idHash string) (tenantID string, expires time.Time, err error) {
	err = s.pool.QueryRow(ctx, `
		select tenant_id, expires_at from sessions
		 where id_hash = $1 and revoked_at is null and expires_at > now()`, idHash).
		Scan(&tenantID, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, err
	}
	_, _ = s.pool.Exec(ctx,
		`update sessions set last_seen_at = now() where id_hash = $1`, idHash)
	return tenantID, expires, nil
}

// RevokeSession 让一条会话立刻失效。
func (s *Store) RevokeSession(ctx context.Context, idHash string) error {
	_, err := s.pool.Exec(ctx,
		`update sessions set revoked_at = now() where id_hash = $1 and revoked_at is null`, idHash)
	return err
}

// RevokeSessionByID 供管理页按公开 id 撤销。
func (s *Store) RevokeSessionByID(ctx context.Context, tenantID, sessionID string) error {
	tag, err := s.pool.Exec(ctx, `
		update sessions set revoked_at = now()
		 where id = $1 and tenant_id = $2 and revoked_at is null`, sessionID, tenantID)
	if err != nil {
		return fmt.Errorf("store: revoke session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListSessions 列出仍然有效的登录会话，供管理页"退出其他设备"。
func (s *Store) ListSessions(ctx context.Context, tenantID string) ([]model.Session, error) {
	rows, err := s.pool.Query(ctx, `
		select id, user_agent, ip, created_at, last_seen_at, expires_at
		  from sessions
		 where tenant_id = $1 and revoked_at is null and expires_at > now()
		 order by last_seen_at desc`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: list sessions: %w", err)
	}
	defer rows.Close()

	out := make([]model.Session, 0, 4)
	for rows.Next() {
		var s model.Session
		if err := rows.Scan(&s.ID, &s.UserAgent, &s.IP, &s.CreatedAt, &s.LastSeenAt, &s.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CleanupSessions 删除过期与已撤销的会话。
func (s *Store) CleanupSessions(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx,
		`delete from sessions where expires_at < now() or revoked_at is not null`)
	if err != nil {
		return 0, fmt.Errorf("store: cleanup sessions: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

var _ = pgtype.Timestamptz{}
