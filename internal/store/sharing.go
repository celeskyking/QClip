package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/id"
	"github.com/sky/cloud-clipdaboard/internal/model"
)

// ---------------- 线程 ----------------

// CreateThread 创建一个调研线程。
func (s *Store) CreateThread(ctx context.Context, tenantID, title string) (model.Thread, error) {
	if title == "" {
		title = "未命名调研"
	}
	threadID := id.New()
	_, err := s.db.Exec(ctx,
		`insert into threads (id, tenant_id, title) values ($1, $2, $3)`,
		threadID, tenantID, title)
	if err != nil {
		return model.Thread{}, fmt.Errorf("store: create thread: %w", err)
	}
	return s.GetThread(ctx, tenantID, threadID)
}

// ListThreads 返回租户自己的线程。
func (s *Store) ListThreads(ctx context.Context, tenantID string) ([]model.Thread, error) {
	rows, err := s.db.Query(ctx, `
		select t.id, t.title, t.summary, t.created_at, t.updated_at,
		       (select count(*) from thread_items ti where ti.thread_id = t.id)
		  from threads t
		 where t.tenant_id = $1 and t.deleted_at is null
		 order by t.updated_at desc`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: list threads: %w", err)
	}
	defer rows.Close()

	out := make([]model.Thread, 0, 8)
	for rows.Next() {
		var t model.Thread
		if err := rows.Scan(&t.ID, &t.Title, &t.Summary, &t.CreatedAt, &t.UpdatedAt, &t.ItemCount); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetThread 返回线程及其条目（仅限拥有者）。
func (s *Store) GetThread(ctx context.Context, tenantID, threadID string) (model.Thread, error) {
	var t model.Thread
	err := s.db.QueryRow(ctx, `
		select t.id, t.title, t.summary, t.created_at, t.updated_at,
		       (select count(*) from thread_items ti where ti.thread_id = t.id)
		  from threads t
		 where t.id = $1 and t.tenant_id = $2 and t.deleted_at is null`,
		threadID, tenantID).
		Scan(&t.ID, &t.Title, &t.Summary, &t.CreatedAt, &t.UpdatedAt, &t.ItemCount)
	if errors.Is(err, errNoRows) {
		return model.Thread{}, ErrNotFound
	}
	if err != nil {
		return model.Thread{}, fmt.Errorf("store: get thread: %w", err)
	}
	return t, nil
}

// ThreadItems 返回线程里的条目，按加入顺序。
func (s *Store) ThreadItems(ctx context.Context, threadID string) ([]model.Item, error) {
	rows, err := s.db.Query(ctx, `
		select `+itemColsQ+`
		  from items i
		  join thread_items ti on ti.item_id = i.id
		 where ti.thread_id = $1 and i.deleted_at is null
		 order by ti.position, ti.added_at`, threadID)
	if err != nil {
		return nil, fmt.Errorf("store: thread items: %w", err)
	}
	defer rows.Close()

	out := make([]model.Item, 0, 8)
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// AddThreadItem 把一条捕获加入线程。两边都必须属于同一个租户。
func (s *Store) AddThreadItem(ctx context.Context, tenantID, threadID, itemID string) error {
	if _, err := s.GetThread(ctx, tenantID, threadID); err != nil {
		return err
	}
	if _, err := s.GetItem(ctx, tenantID, itemID); err != nil {
		return err
	}
	// SQLite 对 "INSERT ... SELECT ... ON CONFLICT" 有解析歧义，
	// 用标量子查询的 VALUES 形式，Postgres/SQLite 都能跑。
	_, err := s.db.Exec(ctx, `
		insert into thread_items (thread_id, item_id, position)
		values ($1, $2, (select coalesce(max(position), 0) + 1 from thread_items where thread_id = $1))
		on conflict (thread_id, item_id) do nothing`, threadID, itemID)
	if err != nil {
		return fmt.Errorf("store: add thread item: %w", err)
	}
	_, _ = s.db.Exec(ctx, `update threads set updated_at = now() where id = $1`, threadID)
	return nil
}

// RemoveThreadItem 从线程里移除条目（不删除条目本身）。
func (s *Store) RemoveThreadItem(ctx context.Context, tenantID, threadID, itemID string) error {
	if _, err := s.GetThread(ctx, tenantID, threadID); err != nil {
		return err
	}
	tag, err := s.db.Exec(ctx,
		`delete from thread_items where thread_id = $1 and item_id = $2`, threadID, itemID)
	if err != nil {
		return fmt.Errorf("store: remove thread item: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	_, _ = s.db.Exec(ctx, `update threads set updated_at = now() where id = $1`, threadID)
	return nil
}

// ThreadForReader 供被共享方读取：校验 grant 后返回线程与条目。
func (s *Store) ThreadForReader(ctx context.Context, readerTenant, threadID string) (model.Thread, []model.Item, error) {
	if !s.canReadThread(ctx, readerTenant, threadID) {
		return model.Thread{}, nil, ErrNotFound
	}

	var t model.Thread
	err := s.db.QueryRow(ctx, `
		select t.id, t.title, t.summary, t.created_at, t.updated_at,
		       (select count(*) from thread_items ti where ti.thread_id = t.id)
		  from threads t where t.id = $1 and t.deleted_at is null`, threadID).
		Scan(&t.ID, &t.Title, &t.Summary, &t.CreatedAt, &t.UpdatedAt, &t.ItemCount)
	if err != nil {
		return model.Thread{}, nil, ErrNotFound
	}

	// 快照式共享只返回授权那一刻的条目。
	items, err := s.sharedThreadItems(ctx, readerTenant, threadID)
	if err != nil {
		return model.Thread{}, nil, err
	}
	// ItemCount 必须按"对方能看到的条数"算，否则界面会显示 2 条却只列出 1 条。
	t.ItemCount = len(items)
	return t, items, nil
}

func (s *Store) sharedThreadItems(ctx context.Context, readerTenant, threadID string) ([]model.Item, error) {
	rows, err := s.db.Query(ctx, `
		select distinct `+itemColsQ+`
		  from items i
		  join thread_items ti on ti.item_id = i.id
		  join grants g on g.resource_type = 'thread' and g.resource_id = $2
		       and g.grantee_id = $1 and g.revoked_at is null
		       and (g.expires_at is null or g.expires_at > now())
		  left join grant_items gi on gi.grant_id = g.id and gi.item_id = i.id
		 where ti.thread_id = $2 and i.deleted_at is null
		   and (g.live or gi.item_id is not null)
		 order by i.captured_at`, readerTenant, threadID)
	if err != nil {
		return nil, fmt.Errorf("store: shared thread items: %w", err)
	}
	defer rows.Close()

	out := make([]model.Item, 0, 8)
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ---------------- 授权 ----------------

// CreateGrantInput 描述一次共享。
type CreateGrantInput struct {
	ResourceType  string
	ResourceID    string
	GranteeHandle string
	Live          bool
	ExpiresAt     *time.Time
}

// CreateGrant 建立一条只读授权。
func (s *Store) CreateGrant(ctx context.Context, grantorTenant string, in CreateGrantInput) (model.Grant, error) {
	granteeID, err := s.TenantIDByHandle(ctx, in.GranteeHandle)
	if err != nil {
		return model.Grant{}, fmt.Errorf("找不到这个用户：%w", err)
	}
	if granteeID == grantorTenant {
		return model.Grant{}, errors.New("不能共享给自己")
	}
	if in.ResourceType != "item" && in.ResourceType != "thread" {
		return model.Grant{}, errors.New("resource_type 只能是 item 或 thread")
	}

	// 只允许共享自己拥有的东西。
	switch in.ResourceType {
	case "item":
		if _, err := s.GetItem(ctx, grantorTenant, in.ResourceID); err != nil {
			return model.Grant{}, ErrNotFound
		}
	case "thread":
		if _, err := s.GetThread(ctx, grantorTenant, in.ResourceID); err != nil {
			return model.Grant{}, ErrNotFound
		}
	}

	grantID := id.New()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return model.Grant{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx, `
		insert into grants (id, grantor_tenant, resource_type, resource_id,
		                    grantee_type, grantee_id, mode, live, expires_at)
		values ($1,$2,$3,$4,'tenant',$5,'read',$6,$7)`,
		grantID, grantorTenant, in.ResourceType, in.ResourceID, granteeID, in.Live, in.ExpiresAt)
	if err != nil {
		return model.Grant{}, fmt.Errorf("store: create grant: %w", err)
	}

	// 快照：把此刻的线程条目固化下来，之后新增的不会自动可见。
	if in.ResourceType == "thread" && !in.Live {
		if _, err := tx.Exec(ctx, `
			insert into grant_items (grant_id, item_id)
			select $1, ti.item_id from thread_items ti where ti.thread_id = $2`,
			grantID, in.ResourceID); err != nil {
			return model.Grant{}, fmt.Errorf("store: snapshot grant: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return model.Grant{}, err
	}
	return s.getGrant(ctx, grantorTenant, grantID)
}

func (s *Store) getGrant(ctx context.Context, grantorTenant, grantID string) (model.Grant, error) {
	var (
		g        model.Grant
		expires  nullTime
		handle   sql.NullString
		resTitle sql.NullString
	)
	err := s.db.QueryRow(ctx, `
		select g.id, g.resource_type, g.resource_id, g.grantee_id, t.handle,
		       g.mode, g.live, g.expires_at, g.created_at,
		       coalesce(
		         case when g.resource_type = 'item'
		              then (select title from items where id = g.resource_id)
		              else (select title from threads where id = g.resource_id) end, '')
		  from grants g
		  join tenants t on t.id = g.grantee_id
		 where g.id = $1 and g.grantor_tenant = $2`,
		grantID, grantorTenant).
		Scan(&g.ID, &g.ResourceType, &g.ResourceID, &g.GranteeID, &handle,
			&g.Mode, &g.Live, &expires, &g.CreatedAt, &resTitle)
	if errors.Is(err, errNoRows) {
		return model.Grant{}, ErrNotFound
	}
	if err != nil {
		return model.Grant{}, fmt.Errorf("store: get grant: %w", err)
	}
	g.GranteeHandle = handle.String
	g.ResourceTitle = resTitle.String
	if expires.Valid {
		t := expires.Time
		g.ExpiresAt = &t
	}
	return g, nil
}

// ListGrants 返回我发出去的共享。
func (s *Store) ListGrants(ctx context.Context, grantorTenant string) ([]model.Grant, error) {
	rows, err := s.db.Query(ctx, `
		select g.id from grants g
		 where g.grantor_tenant = $1 and g.revoked_at is null
		 order by g.created_at desc`, grantorTenant)
	if err != nil {
		return nil, fmt.Errorf("store: list grants: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var grantID string
		if err := rows.Scan(&grantID); err != nil {
			return nil, err
		}
		ids = append(ids, grantID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]model.Grant, 0, len(ids))
	for _, grantID := range ids {
		g, err := s.getGrant(ctx, grantorTenant, grantID)
		if err != nil {
			continue
		}
		out = append(out, g)
	}
	return out, nil
}

// RevokeGrant 撤销授权。撤销后对方立刻读不到——因为读权限是每次查询现算的，
// 不存在"已经同步过去的副本"需要清理。
func (s *Store) RevokeGrant(ctx context.Context, grantorTenant, grantID string) error {
	tag, err := s.db.Exec(ctx,
		`update grants set revoked_at = now()
		 where id = $1 and grantor_tenant = $2 and revoked_at is null`, grantID, grantorTenant)
	if err != nil {
		return fmt.Errorf("store: revoke grant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SharedWithMe 返回别人共享给我的内容。
func (s *Store) SharedWithMe(ctx context.Context, tenantID string) ([]model.SharedResource, error) {
	rows, err := s.db.Query(ctx, `
		select g.id, g.resource_type, g.resource_id, g.live, g.expires_at, g.created_at,
		       coalesce(t.handle, ''),
		       coalesce(case when g.resource_type = 'item'
		                     then (select title from items where id = g.resource_id)
		                     else (select title from threads where id = g.resource_id) end, ''),
		       case when g.resource_type = 'thread'
		            then (select count(*) from thread_items ti where ti.thread_id = g.resource_id)
		            else 1 end
		  from grants g
		  left join tenants t on t.id = g.grantor_tenant
		 where g.grantee_id = $1 and g.revoked_at is null
		   and (g.expires_at is null or g.expires_at > now())
		 order by g.created_at desc`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: shared with me: %w", err)
	}
	defer rows.Close()

	out := make([]model.SharedResource, 0, 8)
	for rows.Next() {
		var (
			r       model.SharedResource
			expires nullTime
		)
		if err := rows.Scan(&r.GrantID, &r.ResourceType, &r.ResourceID, &r.Live,
			&expires, &r.CreatedAt, &r.GrantorHandle, &r.Title, &r.ItemCount); err != nil {
			return nil, err
		}
		if expires.Valid {
			t := expires.Time
			r.ExpiresAt = &t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// TenantIDByHandle 按 handle 找租户，用于共享时定位接收者。
func (s *Store) TenantIDByHandle(ctx context.Context, handle string) (string, error) {
	var tenantID string
	err := s.db.QueryRow(ctx, `select id from tenants where handle = $1`, handle).Scan(&tenantID)
	if errors.Is(err, errNoRows) {
		return "", ErrNotFound
	}
	return tenantID, err
}

// ListAudit 返回最近的审计记录，供"谁读过我的内容"这类问题兜底。
func (s *Store) ListAudit(ctx context.Context, tenantID string, limit int) ([]model.AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(ctx, `
		select id, actor_type, actor_id, action, target, ts
		  from audit_events
		 where tenant_id = $1
		 order by ts desc, id desc
		 limit $2`, tenantID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: list audit: %w", err)
	}
	defer rows.Close()

	out := make([]model.AuditEvent, 0, limit)
	for rows.Next() {
		var e model.AuditEvent
		if err := rows.Scan(&e.ID, &e.ActorType, &e.ActorID, &e.Action, &e.Target, &e.TS); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
