package blob

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type fakeStorage struct {
	kind string
	data map[string][]byte
	// 模拟"读不到"（对象不在这个实现里）
	miss bool
}

func (f *fakeStorage) Put(ctx context.Context, tenantID string, r io.Reader, max int64) (string, int64, string, error) {
	b, _ := io.ReadAll(r)
	key := f.kind + "/" + tenantID
	f.data[key] = b
	return key, int64(len(b)), "", nil
}
func (f *fakeStorage) Read(ctx context.Context, key string) ([]byte, error) {
	if f.miss {
		return nil, errors.New("not here")
	}
	if b, ok := f.data[key]; ok {
		return b, nil
	}
	return nil, errors.New("not here")
}
func (f *fakeStorage) Delete(ctx context.Context, key string) error        { delete(f.data, key); return nil }
func (f *fakeStorage) Head(ctx context.Context, key string) (int64, error) { return 0, nil }
func (f *fakeStorage) PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return "", ErrPresignUnsupported
}
func (f *fakeStorage) Kind() string { return f.kind }

// 切换后，老对象必须仍然读得到——这是"只影响新上传"的实现保证。
func TestSwitcherReadsOldObjectsAfterSwitch(t *testing.T) {
	ctx := context.Background()
	local := &fakeStorage{kind: "local", data: map[string][]byte{"local/t1": []byte("old")}}
	sw := NewSwitcher(local)

	s3 := &fakeStorage{kind: "s3", data: map[string][]byte{}}
	sw.Set(s3)

	got, err := sw.Read(ctx, "local/t1")
	if err != nil || string(got) != "old" {
		t.Fatalf("old object should remain readable: %q %v", got, err)
	}

	// 新上传走当前实现。
	key, _, _, err := sw.Put(ctx, "t1", strings.NewReader("new"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key, "s3/") {
		t.Fatalf("new upload should go to current impl, got %q", key)
	}
}

func TestSwitcherReset(t *testing.T) {
	ctx := context.Background()
	local := &fakeStorage{kind: "local", data: map[string][]byte{}}
	sw := NewSwitcher(local)
	sw.Set(&fakeStorage{kind: "s3", data: map[string][]byte{}})

	if got := sw.Reset(); got.Kind() != "local" {
		t.Fatalf("reset should return to local, got %q", got.Kind())
	}
	if _, _, _, err := sw.Put(ctx, "t1", strings.NewReader("x"), 10); err != nil {
		t.Fatal(err)
	}
	if sw.Kind() != "local" {
		t.Fatal("kind should be local after reset")
	}
}
