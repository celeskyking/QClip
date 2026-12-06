package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/auth"
)

// 存储配置是 SQLite 上最容易踩坑的一张表：单行 boolean 主键、bytea、on conflict。
func TestStorageConfigRoundTrip(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()

	cfg, secrets, err := st.GetStorageConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "local" || secrets.AccessKey != "" {
		t.Fatalf("default config = %+v %+v, want local/empty", cfg, secrets)
	}

	want := StorageConfig{
		Provider: "s3", Endpoint: "s3.example.com", Region: "auto",
		Bucket: "qclip-test", UseSSL: true, PathStyle: true,
	}
	if err := st.SaveStorageConfig(ctx, want, StorageSecrets{AccessKey: "AK", SecretKey: "SK"}); err != nil {
		t.Fatal(err)
	}
	got, sec, err := st.GetStorageConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "s3" || got.Bucket != "qclip-test" || !got.HasAccessKey || !got.HasSecretKey {
		t.Fatalf("saved config = %+v", got)
	}
	if sec.AccessKey != "AK" || sec.SecretKey != "SK" {
		t.Fatalf("secrets = %+v", sec)
	}

	// 空密钥表示沿用旧值。
	if err := st.SaveStorageConfig(ctx, got, StorageSecrets{}); err != nil {
		t.Fatal(err)
	}
	_, sec, err = st.GetStorageConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sec.AccessKey != "AK" || sec.SecretKey != "SK" {
		t.Fatalf("empty secrets should keep old values, got %+v", sec)
	}

	if err := st.ClearStorageConfig(ctx); err != nil {
		t.Fatal(err)
	}
	got, _, err = st.GetStorageConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "local" {
		t.Fatalf("after clear provider = %q, want local", got.Provider)
	}
}

func TestNullTimeParsesDatabaseFormats(t *testing.T) {
	for _, raw := range []string{
		"2026-12-06 04:01:33.215136+00",
		"2026-12-06 04:01:33.215136+00:00",
		"2026-12-06 04:01:33+00",
		"2026-12-06T04:01:33.215136Z",
	} {
		var nt nullTime
		if err := nt.Scan(raw); err != nil || !nt.Valid {
			t.Fatalf("Scan(%q) = %v, valid=%v", raw, err, nt.Valid)
		}
	}
}

func TestFirstOwnerAndSetOwner(t *testing.T) {
	st := newIsolatedStore(t)
	ctx := context.Background()

	hash, _ := auth.HashPassword("owner-password")
	tenantID, err := st.CreateFirstOwner(ctx, "admin", hash)
	if err != nil {
		t.Fatal(err)
	}
	if _, owner, err := st.TenantSettings(ctx, tenantID); err != nil || !owner {
		t.Fatalf("first tenant owner=%v err=%v", owner, err)
	}
	if _, err := st.CreateFirstOwner(ctx, "another", hash); !errors.Is(err, ErrConflict) {
		t.Fatalf("second CreateFirstOwner = %v, want ErrConflict", err)
	}

	otherID, _, err := st.CreateTenant(ctx, "member", "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.db.Exec(context.Background(), `delete from tenants where id in ($1, $2)`, tenantID, otherID)
	})
	if err := st.SetOwner(ctx, "member"); err != nil {
		t.Fatal(err)
	}
	if _, owner, _ := st.TenantSettings(ctx, otherID); !owner {
		t.Fatal("member should be owner after SetOwner")
	}
	if _, owner, _ := st.TenantSettings(ctx, tenantID); owner {
		t.Fatal("old owner should be demoted")
	}
}

func TestInviteAndSessionFlow(t *testing.T) {
	st := newIsolatedStore(t)
	ctx := context.Background()

	ownerID, _, err := st.CreateTenant(ctx, "owner-"+randHex(4), "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.db.Exec(context.Background(), `delete from tenants where id = $1`, ownerID)
	})
	invite, token, err := st.CreateInvite(ctx, ownerID, "test note", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	handle, expires, err := st.InvitePreview(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if handle == "" || expires.Before(time.Now()) {
		t.Fatalf("preview = %q %v", handle, expires)
	}

	newHandle := "invited-" + randHex(4)
	hash, _ := auth.HashPassword("invited-password")
	memberID, err := st.AcceptInvite(ctx, token, newHandle, hash)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.db.Exec(context.Background(), `delete from tenants where id = $1`, memberID)
	})
	if _, _, err := st.InvitePreview(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("used invite preview = %v, want ErrNotFound", err)
	}

	expiresAt, err := st.CreateSession(ctx, memberID, "hash-"+invite.ID, "test-agent", "127.0.0.1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !expiresAt.After(time.Now()) {
		t.Fatal("session should expire in the future")
	}
	gotTenant, gotExpires, err := st.SessionByHash(ctx, "hash-"+invite.ID)
	if err != nil || gotTenant != memberID || gotExpires.IsZero() {
		t.Fatalf("SessionByHash = %q %v %v", gotTenant, gotExpires, err)
	}
	sessions, err := st.ListSessions(ctx, memberID)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions = %d %v", len(sessions), err)
	}
	if err := st.RevokeSessionByID(ctx, memberID, sessions[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.SessionByHash(ctx, "hash-"+invite.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked session = %v, want ErrNotFound", err)
	}
}

func TestSweepExpiredItems(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()
	tenantID, _ := newTenant(t, st)

	itemID := putTextItem(t, st, tenantID, "过期", "会被清理的内容")
	if _, err := st.db.Exec(ctx, `update items set expires_at = $1 where id = $2`,
		time.Now().Add(-time.Hour), itemID); err != nil {
		t.Fatal(err)
	}
	n, err := st.Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("sweep removed %d items, want 1", n)
	}
	if _, err := st.GetItem(ctx, tenantID, itemID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("swept item still visible: %v", err)
	}
}

func TestTouchSeenSQLite(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()
	tenantID, _ := newTenant(t, st)

	a := putTextItem(t, st, tenantID, "a", "内容 a")
	b := putTextItem(t, st, tenantID, "b", "内容 b")
	if err := st.TouchSeen(ctx, tenantID, []string{a, b}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, b} {
		it, err := st.GetItem(ctx, tenantID, id)
		if err != nil {
			t.Fatal(err)
		}
		if it.SeenCount != 2 {
			t.Fatalf("item %s seen_count = %d, want 2", id, it.SeenCount)
		}
	}
}
