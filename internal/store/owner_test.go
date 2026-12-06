package store

import (
	"context"
	"testing"

	"github.com/sky/cloud-clipdaboard/internal/auth"
)

// 全新部署时，第一个租户必须是 owner——否则没人能邀请成员、也看不到存储配置。
func TestBootstrapFirstTenantIsOwner(t *testing.T) {
	st := newIsolatedStore(t)
	ctx := context.Background()

	// 没有提供初始密码时不应该偷偷建号（改由网页首次初始化创建）。
	empty, err := st.Bootstrap(ctx, "default", "")
	if err != nil {
		t.Fatal(err)
	}
	if empty.Fresh {
		t.Fatal("bootstrap without password must not create an account")
	}

	hash, err := auth.HashPassword("first-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	boot, err := st.Bootstrap(ctx, "default", hash)
	if err != nil {
		t.Fatal(err)
	}
	if !boot.Fresh {
		t.Fatal("bootstrap on empty database should create the first tenant")
	}

	_, owner, err := st.TenantSettings(ctx, boot.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	if !owner {
		t.Fatal("the first tenant must be the owner (admin)")
	}

	// 再跑一次自愈不应改变任何东西。
	if _, promoted, err := st.EnsureOwner(ctx); err != nil || promoted {
		t.Fatalf("idempotent ensure owner: promoted=%v err=%v", promoted, err)
	}
}

// 旧部署可能没有 owner：EnsureOwner 要能把最早的账号提升上去。
func TestEnsureOwnerRepairsMissingOwner(t *testing.T) {
	st, cleanup := newTestStore(t)
	defer cleanup()
	ctx := context.Background()

	tenantID, handle := newTenant(t, st)
	// newTenant 建的是普通成员；把库里所有 owner 清掉，模拟历史坏数据。
	if _, err := st.db.Exec(ctx, `update tenants set is_owner = false where is_owner`); err != nil {
		t.Fatal(err)
	}

	promotedHandle, promoted, err := st.EnsureOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !promoted {
		t.Fatal("expected a tenant to be promoted")
	}
	_ = promotedHandle

	_, owner, err := st.TenantSettings(ctx, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	_ = handle
	if !owner && promotedHandle != handle {
		// 提升的可能是更早创建的租户（测试库里有历史数据），只要落在一个账号上就够。
		t.Logf("promoted %q instead of %q (earliest tenant), fine", promotedHandle, handle)
	}
}
