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

// 邀请制的三个约束：
//   1. 只有 owner 能发（handler 里校验）；
//   2. 一次性：被接受后立刻失效；
//   3. 有效期 + 可撤销：链接泄露也有止损手段。

// CreateInvite 生成一枚邀请，返回明文 token（只此一次）与记录。
func (s *Store) CreateInvite(ctx context.Context, inviterTenant, note string, ttl time.Duration) (model.Invite, string, error) {
	token, err := newInviteToken()
	if err != nil {
		return model.Invite{}, "", err
	}
	expires := time.Now().Add(ttl)
	invite := model.Invite{
		ID:        id.New(),
		Note:      note,
		CreatedAt: time.Now(),
		ExpiresAt: expires,
	}
	_, err = s.pool.Exec(ctx, `
		insert into invites (id, token_hash, inviter_tenant, note, expires_at)
		values ($1, $2, $3, $4, $5)`,
		invite.ID, hashInviteToken(token), inviterTenant, note, expires)
	if err != nil {
		return model.Invite{}, "", fmt.Errorf("store: create invite: %w", err)
	}
	return invite, token, nil
}

// ListInvites 列出我发出的邀请（含已用/已过期，便于核对）。
func (s *Store) ListInvites(ctx context.Context, inviterTenant string) ([]model.Invite, error) {
	rows, err := s.pool.Query(ctx, `
		select id, note, created_at, expires_at, accepted_at, revoked_at
		  from invites
		 where inviter_tenant = $1
		 order by created_at desc
		 limit 50`, inviterTenant)
	if err != nil {
		return nil, fmt.Errorf("store: list invites: %w", err)
	}
	defer rows.Close()

	out := make([]model.Invite, 0, 8)
	for rows.Next() {
		var (
			inv      model.Invite
			accepted pgtype.Timestamptz
			revoked  pgtype.Timestamptz
		)
		if err := rows.Scan(&inv.ID, &inv.Note, &inv.CreatedAt, &inv.ExpiresAt, &accepted, &revoked); err != nil {
			return nil, err
		}
		if accepted.Valid {
			t := accepted.Time
			inv.AcceptedAt = &t
		}
		if revoked.Valid {
			t := revoked.Time
			inv.RevokedAt = &t
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// RevokeInvite 撤销一枚还没被接受的邀请。
func (s *Store) RevokeInvite(ctx context.Context, inviterTenant, inviteID string) error {
	tag, err := s.pool.Exec(ctx, `
		update invites set revoked_at = now()
		 where id = $1 and inviter_tenant = $2 and revoked_at is null and accepted_at is null`,
		inviteID, inviterTenant)
	if err != nil {
		return fmt.Errorf("store: revoke invite: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// InvitePreview 给接受页看：邀请人是谁、什么时候过期。
// 只返回非敏感信息——链接本身就是凭据。
func (s *Store) InvitePreview(ctx context.Context, token string) (inviterHandle string, expires time.Time, err error) {
	err = s.pool.QueryRow(ctx, `
		select t.handle, i.expires_at
		  from invites i join tenants t on t.id = i.inviter_tenant
		 where i.token_hash = $1 and i.accepted_at is null and i.revoked_at is null
		   and i.expires_at > now()`, hashInviteToken(token)).
		Scan(&inviterHandle, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, ErrNotFound
	}
	return inviterHandle, expires, err
}

// AcceptInvite 消费邀请并创建成员。
//
// 整个动作在一个事务里：先锁定邀请行再建账号，避免同一条链接被并发接受两次。
func (s *Store) AcceptInvite(ctx context.Context, token, handle, passwordHash string) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var inviteID, inviterTenant string
	err = tx.QueryRow(ctx, `
		update invites set accepted_at = now()
		 where token_hash = $1 and accepted_at is null and revoked_at is null and expires_at > now()
		 returning id, inviter_tenant`, hashInviteToken(token)).
		Scan(&inviteID, &inviterTenant)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("store: consume invite: %w", err)
	}

	var exists int
	if err := tx.QueryRow(ctx, `select count(*) from tenants where handle = $1`, handle).Scan(&exists); err != nil {
		return "", err
	}
	if exists > 0 {
		return "", ErrConflict
	}

	tenantID, err := createTenantTx(ctx, tx, s.kek, handle, passwordHash)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx,
		`update invites set accepted_tenant = $1 where id = $2`, tenantID, inviteID); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return tenantID, nil
}
