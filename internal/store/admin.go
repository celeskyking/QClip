package store

import (
	"context"
	"fmt"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/id"
	"github.com/sky/cloud-clipdaboard/internal/model"
)

// Stats 是管理页需要的汇总数字。
// 单个查询里用子查询算完，避免管理页一打开就打七八次库。
func (s *Store) Stats(ctx context.Context, tenantID string) (model.Stats, error) {
	var (
		st          model.Stats
		lastCapture nullTime
	)
	err := s.db.QueryRow(ctx, `
		select
		  (select count(*) from items where tenant_id = $1 and deleted_at is null),
		  (select count(*) from items where tenant_id = $1 and state = 'promoted' and deleted_at is null),
		  (select coalesce(sum(bytes), 0) from items where tenant_id = $1 and deleted_at is null),
		  (select count(*) from threads where tenant_id = $1 and deleted_at is null),
		  (select count(*) from grants where grantor_tenant = $1 and revoked_at is null
		     and (expires_at is null or expires_at > now())),
		  (select count(*) from grants where grantee_id = $1 and revoked_at is null
		     and (expires_at is null or expires_at > now())),
		  (select count(*) from devices where tenant_id = $1 and revoked_at is null),
		  (select max(captured_at) from items where tenant_id = $1 and deleted_at is null)`,
		tenantID).
		Scan(&st.Items, &st.Promoted, &st.Bytes, &st.Threads,
			&st.GrantsOut, &st.SharedIn, &st.Devices, &lastCapture)
	if err != nil {
		return model.Stats{}, fmt.Errorf("store: stats: %w", err)
	}
	if lastCapture.Valid {
		t := lastCapture.Time
		st.LastCaptureAt = &t
	}
	return st, nil
}

// ListDevices 列出本租户的设备与令牌。
// 令牌本身只存哈希，所以这里永远拿不回明文——只能看到"有哪些设备"。
func (s *Store) ListDevices(ctx context.Context, tenantID string) ([]model.Device, error) {
	rows, err := s.db.Query(ctx, `
		select id, name, platform, `+s.scopeExpr("scopes")+`, created_at, last_seen_at, revoked_at
		  from devices
		 where tenant_id = $1
		 order by created_at desc, id desc`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("store: list devices: %w", err)
	}
	defer rows.Close()

	out := make([]model.Device, 0, 4)
	for rows.Next() {
		var (
			d         model.Device
			scopesRaw string
			lastSeen  nullTime
			revoked   nullTime
		)
		if err := rows.Scan(&d.ID, &d.Name, &d.Platform, &scopesRaw, &d.CreatedAt, &lastSeen, &revoked); err != nil {
			return nil, err
		}
		scopes := parseScopes(scopesRaw)
		if len(scopes) == 0 {
			scopes = []string{"read:self", "write:self"}
		}
		d.Scopes = scopes
		if lastSeen.Valid {
			t := lastSeen.Time
			d.LastSeenAt = &t
		}
		if revoked.Valid {
			t := revoked.Time
			d.RevokedAt = &t
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// CreateDevice 签发一枚新令牌，返回值只在这一次出现。
func (s *Store) CreateDeviceNamed(ctx context.Context, tenantID, name, platform string) (model.Device, string, error) {
	return s.CreateDeviceNamedScoped(ctx, tenantID, name, platform, nil)
}

// CreateDeviceNamedScoped 签发指定 scope 的令牌，并把它对应的设备记录返回。
func (s *Store) CreateDeviceNamedScoped(ctx context.Context, tenantID, name, platform string, scopes []string) (model.Device, string, error) {
	token, err := s.CreateDeviceScoped(ctx, tenantID, name, platform, scopes)
	if err != nil {
		return model.Device{}, "", err
	}
	devices, err := s.ListDevices(ctx, tenantID)
	if err != nil {
		return model.Device{}, "", err
	}
	// 刚插入的那条在列表最前面（按 created_at desc）。
	if len(devices) > 0 {
		return devices[0], token, nil
	}
	return model.Device{ID: id.New(), Name: name, Platform: platform, Scopes: scopes, CreatedAt: time.Now()}, token, nil
}

// RevokeDevice 让某个令牌立刻失效。已经发出去的请求不再有效——
// 因为鉴权每次都查库，不做缓存。
func (s *Store) RevokeDevice(ctx context.Context, tenantID, deviceID string) error {
	tag, err := s.db.Exec(ctx,
		`update devices set revoked_at = now()
		 where id = $1 and tenant_id = $2 and revoked_at is null`, deviceID, tenantID)
	if err != nil {
		return fmt.Errorf("store: revoke device: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
