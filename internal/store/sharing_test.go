package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sky/cloud-clipdaboard/internal/blob"
	"github.com/sky/cloud-clipdaboard/internal/envelope"
	"github.com/sky/cloud-clipdaboard/internal/id"
)

// 默认用 SQLite 跑（零依赖、每个测试一个临时文件）；
// 设置 CTX_TEST_DSN 时改用真实 Postgres：
//
//	CTX_TEST_DSN="postgres://ctx:ctx-dev-only@127.0.0.1:5433/ctx?sslmode=disable" go test ./internal/store
//
// SQLite 是个人使用的默认后端，所以不能只测 Postgres。

// newIsolatedStore 给需要"空库"的测试用：
// SQLite 每个测试一个临时文件；Postgres 建一个临时 database，测完删掉。
func newIsolatedStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("CTX_TEST_DSN")
	if dsn == "" {
		st, _ := newTestStore(t)
		return st
	}

	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	dbName := "qclip_test_" + strings.ToLower(randHex(4))
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `create database `+dbName); err != nil {
		admin.Close()
		t.Skipf("cannot create temp database: %v", err)
	}
	admin.Close()
	t.Cleanup(func() {
		clean, err := pgxpool.New(context.Background(), dsn)
		if err != nil {
			return
		}
		defer clean.Close()
		_, _ = clean.Exec(context.Background(), `drop database if exists `+dbName)
	})

	u.Path = "/" + dbName
	kek, err := envelope.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := Open(ctx, u.String(), kek, blobs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return st
}

func newTestStore(t *testing.T) (*Store, func()) {
	t.Helper()
	dsn := os.Getenv("CTX_TEST_DSN")
	if dsn == "" {
		dsn = "sqlite://" + filepath.Join(t.TempDir(), "qclip-test.db")
	}
	kek, err := envelope.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := blob.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, err := Open(ctx, dsn, kek, blobs)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// 用 t.Cleanup 而不是返回的 func：t.Cleanup 是后进先出，
	// 这样"删租户"会排在"关连接池"之前执行。之前用 defer 关池，
	// 结果清理跑在池关闭之后，测试租户全留在库里了。
	t.Cleanup(st.Close)
	return st, func() {}
}

func newTenant(t *testing.T, st *Store) (tenantID, handle string) {
	t.Helper()
	handle = "test-" + randHex(6)
	tenantID, _, err := st.CreateTenant(context.Background(), handle, "test-device")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	t.Cleanup(func() {
		// 级联删除该租户的全部数据。
		_, _ = st.db.Exec(context.Background(), `delete from tenants where id = $1`, tenantID)
	})
	return tenantID, handle
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func putItem(t *testing.T, st *Store, tenantID, title string, ttl time.Duration) string {
	t.Helper()
	itemID := id.New()
	cek, err := envelope.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	ct, err := envelope.Seal(cek, []byte("hello from "+title), []byte(itemID))
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateItem(context.Background(), tenantID, CreateItemInput{
		ID: itemID, Kind: "text", Title: title, Mime: "text/plain",
		Bytes: int64(len(ct)), Sha256: envelope.SHA256Hex(ct),
		ContentCT: ct, CEK: cek, TTL: ttl,
	})
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	return itemID
}

// TestTenantIsolation 是这套系统最重要的一条测试：
// 拿 A 的 id 用 B 的身份去读，必须拿不到。
func TestTenantIsolation(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()

	tenantA, _ := newTenant(t, st)
	tenantB, _ := newTenant(t, st)
	itemID := putItem(t, st, tenantA, "A 的私密笔记", time.Hour)

	if _, err := st.GetItem(ctx, tenantB, itemID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetItem across tenants: want ErrNotFound, got %v", err)
	}
	if _, _, err := st.ItemFor(ctx, tenantB, itemID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ItemFor across tenants: want ErrNotFound, got %v", err)
	}
	if _, err := st.ContentFor(ctx, tenantB, itemID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ContentFor across tenants: want ErrNotFound, got %v", err)
	}
}

func TestItemShareAndRevoke(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()

	tenantA, handleA := newTenant(t, st)
	tenantB, handleB := newTenant(t, st)
	itemID := putItem(t, st, tenantA, "共享笔记", time.Hour)

	grant, err := st.CreateGrant(ctx, tenantA, CreateGrantInput{
		ResourceType: "item", ResourceID: itemID, GranteeHandle: handleB,
	})
	if err != nil {
		t.Fatalf("create grant: %v", err)
	}
	if grant.GranteeHandle != handleB {
		t.Fatalf("grant grantee = %q, want %q", grant.GranteeHandle, handleB)
	}

	item, shared, err := st.ItemFor(ctx, tenantB, itemID)
	if err != nil {
		t.Fatalf("granted read failed: %v", err)
	}
	if !shared {
		t.Fatal("granted read should report shared=true")
	}
	if item.TenantID != tenantA {
		t.Fatal("shared item must keep its owner tenant")
	}
	plain, err := st.ContentFor(ctx, tenantB, itemID)
	if err != nil || string(plain) != "hello from 共享笔记" {
		t.Fatalf("content via share: %q, %v", plain, err)
	}

	// 撤销后必须立刻失效，不依赖任何缓存或同步。
	if err := st.RevokeGrant(ctx, tenantA, grant.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, _, err := st.ItemFor(ctx, tenantB, itemID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after revoke: want ErrNotFound, got %v", err)
	}

	// 不能共享给自己。
	if _, err := st.CreateGrant(ctx, tenantA, CreateGrantInput{
		ResourceType: "item", ResourceID: itemID, GranteeHandle: handleA,
	}); err == nil {
		t.Fatal("sharing to self should fail")
	}

	// 不能共享别人的东西：B 拿着 A 的 item id 去共享给第三方，必须失败。
	_, handleC := newTenant(t, st)
	if _, err := st.CreateGrant(ctx, tenantB, CreateGrantInput{
		ResourceType: "item", ResourceID: itemID, GranteeHandle: handleC,
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("sharing someone else's item should fail, got %v", err)
	}
}

func TestThreadShareSnapshotVsLive(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()

	tenantA, _ := newTenant(t, st)
	tenantB, handleB := newTenant(t, st)

	thread, err := st.CreateThread(ctx, tenantA, "OpenViking 调研")
	if err != nil {
		t.Fatal(err)
	}
	first := putItem(t, st, tenantA, "第一条", time.Hour)
	if err := st.AddThreadItem(ctx, tenantA, thread.ID, first); err != nil {
		t.Fatal(err)
	}

	// 快照式共享：授权之后新增的条目不应自动可见。
	if _, err := st.CreateGrant(ctx, tenantA, CreateGrantInput{
		ResourceType: "thread", ResourceID: thread.ID, GranteeHandle: handleB, Live: false,
	}); err != nil {
		t.Fatal(err)
	}

	second := putItem(t, st, tenantA, "第二条", time.Hour)
	if err := st.AddThreadItem(ctx, tenantA, thread.ID, second); err != nil {
		t.Fatal(err)
	}

	_, items, err := st.ThreadForReader(ctx, tenantB, thread.ID)
	if err != nil {
		t.Fatalf("read shared thread: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("snapshot should expose 1 item, got %d", len(items))
	}
	if _, _, err := st.ItemFor(ctx, tenantB, second); !errors.Is(err, ErrNotFound) {
		t.Fatal("new item must stay invisible under snapshot share")
	}

	// 实时共享：新增条目立刻可见。
	if _, err := st.CreateGrant(ctx, tenantA, CreateGrantInput{
		ResourceType: "thread", ResourceID: thread.ID, GranteeHandle: handleB, Live: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ItemFor(ctx, tenantB, second); err != nil {
		t.Fatalf("live share should expose new item: %v", err)
	}

	shared, err := st.SharedWithMe(ctx, tenantB)
	if err != nil {
		t.Fatal(err)
	}
	if len(shared) == 0 {
		t.Fatal("SharedWithMe should list the thread")
	}
}

func TestSharedContentIsReadOnly(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()

	tenantA, _ := newTenant(t, st)
	tenantB, handleB := newTenant(t, st)
	itemID := putItem(t, st, tenantA, "只读内容", time.Hour)

	if _, err := st.CreateGrant(ctx, tenantA, CreateGrantInput{
		ResourceType: "item", ResourceID: itemID, GranteeHandle: handleB,
	}); err != nil {
		t.Fatal(err)
	}

	// 被共享方不能用"自己的身份"去改这条内容。
	if err := st.Promote(ctx, tenantB, itemID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("promote on shared item should fail, got %v", err)
	}
	if err := st.SoftDelete(ctx, tenantB, itemID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete on shared item should fail, got %v", err)
	}
}
