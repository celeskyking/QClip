package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/auth"
	"github.com/sky/cloud-clipdaboard/internal/envelope"
)

func TestDeviceGrantFlow(t *testing.T) {
	st := newIsolatedStore(t)
	ctx := context.Background()

	hash, _ := auth.HashPassword("device-grant-test-password")
	boot, err := st.Bootstrap(ctx, "default", hash)
	if err != nil || !boot.Fresh {
		t.Fatalf("bootstrap: %+v %v", boot, err)
	}

	const userCode = "ABCDEFGH"
	deviceCode := "device-code-secret-1"
	deviceHash := envelope.HashToken(deviceCode)
	if err := st.CreateDeviceGrant(ctx, "QClip.app · test", "mac", userCode, deviceHash, time.Now().Add(10*time.Minute)); err != nil {
		t.Fatalf("CreateDeviceGrant: %v", err)
	}

	if _, err := st.ClaimDeviceGrant(ctx, deviceHash); !errors.Is(err, ErrGrantPending) {
		t.Fatalf("Claim before approve = %v, want ErrGrantPending", err)
	}
	name, err := st.ApproveDeviceGrant(ctx, boot.TenantID, userCode)
	if err != nil || name != "QClip.app · test" {
		t.Fatalf("Approve = %q, %v", name, err)
	}
	if _, err := st.ApproveDeviceGrant(ctx, boot.TenantID, userCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double approve = %v, want ErrNotFound", err)
	}

	claimed, err := st.ClaimDeviceGrant(ctx, deviceHash)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if claimed.TenantID != boot.TenantID || claimed.Token == "" || claimed.Device.Name != "QClip.app · test" {
		t.Fatalf("unexpected claim: %+v", claimed)
	}
	principal, err := st.Authenticate(ctx, claimed.Token)
	if err != nil {
		t.Fatalf("token does not authenticate: %v", err)
	}
	if !principal.CanWrite() {
		t.Fatal("device login token should have write scope")
	}
	if _, err := st.ClaimDeviceGrant(ctx, deviceHash); !errors.Is(err, ErrGrantUsed) {
		t.Fatalf("second claim = %v, want ErrGrantUsed", err)
	}

	// 过期码
	expiredHash := envelope.HashToken("device-code-secret-2")
	if err := st.CreateDeviceGrant(ctx, "Expired", "mac", "ZZZZZZZZ", expiredHash, time.Now().Add(-time.Minute)); err != nil {
		t.Fatalf("CreateDeviceGrant expired: %v", err)
	}
	if _, err := st.ClaimDeviceGrant(ctx, expiredHash); !errors.Is(err, ErrGrantExpired) {
		t.Fatalf("expired claim = %v, want ErrGrantExpired", err)
	}
	if _, err := st.ApproveDeviceGrant(ctx, boot.TenantID, "ZZZZZZZZ"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approve expired = %v, want ErrNotFound", err)
	}
}
