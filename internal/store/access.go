package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
	"github.com/sky/cloud-clipdaboard/internal/model"
)

// 访问控制集中在这个文件里。原则是：
//   - 所有"能不能看"的判断都走 canReadItem / canReadThread，不在 handler 里散落判断；
//   - 读权限每次现算，不缓存——撤销授权要立刻生效，缓存会破坏这个承诺。

// canReadItem 判断 readerTenant 能否读取某条内容。
//
// 三条通路：自己拥有 / 被单独共享 / 所在的线程被共享。
// 快照式授权只认 grant_items 里固化下来的条目，实时授权看线程当前成员。
func (s *Store) canReadItem(ctx context.Context, readerTenant, itemID string) bool {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		select exists(
			select 1 from items i
			 where i.id = $2 and i.tenant_id = $1 and i.deleted_at is null
		) or exists(
			select 1
			  from grants g
			  left join thread_items ti
			         on g.resource_type = 'thread' and ti.thread_id = g.resource_id and ti.item_id = $2
			  left join grant_items gi
			         on g.resource_type = 'thread' and gi.grant_id = g.id and gi.item_id = $2
			 where g.grantee_id = $1
			   and g.revoked_at is null
			   and (g.expires_at is null or g.expires_at > now())
			   and (
			     (g.resource_type = 'item' and g.resource_id = $2)
			     or (g.resource_type = 'thread' and g.live and ti.item_id is not null)
			     or (g.resource_type = 'thread' and not g.live and gi.item_id is not null)
			   )
		)`, readerTenant, itemID).Scan(&ok)
	if err != nil {
		return false
	}
	return ok
}

func (s *Store) canReadThread(ctx context.Context, readerTenant, threadID string) bool {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		select exists(select 1 from threads t
		               where t.id = $2 and t.tenant_id = $1 and t.deleted_at is null)
		    or exists(select 1 from grants g
		               where g.resource_type = 'thread' and g.resource_id = $2
		                 and g.grantee_id = $1 and g.revoked_at is null
		                 and (g.expires_at is null or g.expires_at > now()))`,
		readerTenant, threadID).Scan(&ok)
	if err != nil {
		return false
	}
	return ok
}

// ItemFor 读取一条内容，同时告诉调用方"这是不是别人的共享"。
//
// shared=true 时调用方必须按只读处理：不能 promote、不能 delete、不能加入自己的线程。
func (s *Store) ItemFor(ctx context.Context, readerTenant, itemID string) (model.Item, bool, error) {
	it, err := s.GetItem(ctx, readerTenant, itemID)
	if err == nil {
		return it, false, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return model.Item{}, false, err
	}

	if !s.canReadItem(ctx, readerTenant, itemID) {
		return model.Item{}, false, ErrNotFound
	}

	// 跨租户读取：只能按 id 直查。这一步的安全性完全由上面的 canReadItem 保证。
	it, err = scanItem(s.pool.QueryRow(ctx,
		`select `+itemCols+` from items where id = $1 and deleted_at is null`, itemID))
	if err != nil {
		return model.Item{}, false, ErrNotFound
	}
	return it, true, nil
}

// ContentFor 解密一条内容。密钥来自内容所属的租户，而不是读取者的租户——
// 共享的是"授权读"，不是"把密钥给对方"。
func (s *Store) ContentFor(ctx context.Context, readerTenant, itemID string) ([]byte, error) {
	it, _, err := s.ItemFor(ctx, readerTenant, itemID)
	if err != nil {
		return nil, err
	}
	return s.decryptItem(ctx, it)
}

// Content 保留给"已知是自己租户"的内部调用方（MCP 旧路径）。
func (s *Store) Content(ctx context.Context, tenantID, itemID string) ([]byte, error) {
	return s.ContentFor(ctx, tenantID, itemID)
}

func (s *Store) decryptItem(ctx context.Context, it model.Item) ([]byte, error) {
	dek, err := s.dek(ctx, it.TenantID)
	if err != nil {
		return nil, err
	}
	cek, err := envelope.Open(dek, it.CEKWrapped, itemAAD(it.TenantID, it.ID))
	if err != nil {
		return nil, fmt.Errorf("store: unwrap cek: %w", err)
	}

	var ciphertext []byte
	switch {
	case len(it.ContentCT) > 0:
		ciphertext = it.ContentCT
	case it.BlobKey != "":
		ciphertext, err = s.blob.Read(ctx, it.BlobKey)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("store: item %s has no content", it.ID)
	}

	plain, err := envelope.Open(cek, ciphertext, []byte(it.ID))
	if err != nil {
		return nil, fmt.Errorf("store: decrypt content: %w", err)
	}
	return plain, nil
}

// TenantHandle 返回租户的 handle，用于展示"谁共享给我的"。
func (s *Store) TenantHandle(ctx context.Context, tenantID string) (string, error) {
	var handle string
	err := s.pool.QueryRow(ctx, `select handle from tenants where id = $1`, tenantID).Scan(&handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return handle, err
}
