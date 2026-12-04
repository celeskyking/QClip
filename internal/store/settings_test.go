package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/auth"
)

// TestTTLAppliesToNewItemsOnly 验证"时间线遗忘"的语义：
// 改保留时长只影响之后新增的内容，已有条目的到期时间不变。
func TestTTLAppliesToNewItemsOnly(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()
	tenantID, _ := newTenant(t, st)

	old := putItem(t, st, tenantID, "旧条目", 168*time.Hour)

	if err := st.SetTTL(ctx, tenantID, 24); err != nil {
		t.Fatalf("set ttl: %v", err)
	}
	ttl, _, err := st.TenantSettings(ctx, tenantID)
	if err != nil || ttl != 24 {
		t.Fatalf("settings = %d, %v; want 24", ttl, err)
	}

	fresh := putItem(t, st, tenantID, "新条目", 24*time.Hour)

	oldItem, err := st.GetItem(ctx, tenantID, old)
	if err != nil {
		t.Fatal(err)
	}
	newItem, err := st.GetItem(ctx, tenantID, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if oldItem.ExpiresAt == nil || newItem.ExpiresAt == nil {
		t.Fatal("both items should have expiry")
	}
	if !newItem.ExpiresAt.Before(*oldItem.ExpiresAt) {
		t.Fatalf("new item should expire sooner: new=%v old=%v", newItem.ExpiresAt, oldItem.ExpiresAt)
	}
}

func TestCreateMemberSetsPassword(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()

	handle := "member-" + randHex(4)
	hash, err := auth.HashPassword("member-password-123")
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.CreateMember(ctx, handle, hash)
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	if member.CreatedAt.IsZero() {
		t.Fatal("created_at should be populated")
	}

	tenantID, stored, err := st.PasswordByHandle(ctx, handle)
	if err != nil {
		t.Fatalf("password lookup: %v", err)
	}
	if tenantID != member.ID {
		t.Fatal("tenant id mismatch")
	}
	if !auth.VerifyPassword(stored, "member-password-123") {
		t.Fatal("stored password should verify")
	}
	if auth.VerifyPassword(stored, "wrong") {
		t.Fatal("wrong password must not verify")
	}

	// 成员默认不是 owner，且有自己的独立 TTL。
	ttl, owner, err := st.TenantSettings(ctx, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if owner {
		t.Fatal("new member must not be owner")
	}
	if ttl != 168 {
		t.Fatalf("default ttl = %d, want 168", ttl)
	}

	t.Cleanup(func() {
		_, _ = st.pool.Exec(context.Background(), `delete from tenants where id = $1`, tenantID)
	})
}

func TestPasswordHashing(t *testing.T) {
	hash, err := auth.HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, "correct horse") {
		t.Fatal("hash must not contain the password")
	}
	if !strings.HasPrefix(hash, "pbkdf2-sha256$600000$") {
		t.Fatalf("unexpected encoding: %s", hash[:24])
	}
	if !auth.VerifyPassword(hash, "correct horse battery staple") {
		t.Fatal("should verify")
	}
	if auth.VerifyPassword(hash, "correct horse battery stapl") {
		t.Fatal("should not verify a near miss")
	}
	if auth.VerifyPassword("garbage", "x") {
		t.Fatal("malformed hash must not verify")
	}
	if _, err := auth.HashPassword("short"); err == nil {
		t.Fatal("short passwords must be rejected")
	}
}
