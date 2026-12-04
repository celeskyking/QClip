package blob

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// Switcher 让对象存储可以在运行时切换：
// 默认本地，用户在设置页配好 S3 并通过探活后就切过去，随时可以切回。
//
// 用读写锁而不是 atomic.Pointer：切换是低频操作，读多写少，锁的代价可以忽略，
// 但能保证"切换期间的一次 Put 不会一半在旧实现、一半在新实现"。
type Switcher struct {
	mu      sync.RWMutex
	current Storage
	// 切换前用过的实现都留着：老对象还在旧位置，读到它时得能回退过去。
	// 这是"切换只影响新上传"这句话的实现基础。
	known []Storage
}

// NewSwitcher 以 initial 作为当前实现，并把它记为"回退目标"。
func NewSwitcher(initial Storage) *Switcher {
	return &Switcher{current: initial, known: []Storage{initial}}
}

// Get 返回当前实现。
func (s *Switcher) Get() Storage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

// Set 切换当前实现。
func (s *Switcher) Set(next Storage) {
	if next == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current = next
	for _, k := range s.known {
		if k.Kind() == next.Kind() {
			return
		}
	}
	s.known = append(s.known, next)
}

// Reset 回到第一个登记的实现（本地或环境变量指定的那个）。
func (s *Switcher) Reset() Storage {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.known) > 0 {
		s.current = s.known[0]
	}
	return s.current
}

// HealthCheck 透传给支持探活的实现；本地实现永远健康。
func (s *Switcher) HealthCheck(ctx context.Context) error {
	if hc, ok := s.Get().(interface{ HealthCheck(context.Context) error }); ok {
		return hc.HealthCheck(ctx)
	}
	return nil
}

// Kind 返回当前实现名。
func (s *Switcher) Kind() string { return s.Get().Kind() }

func (s *Switcher) Put(ctx context.Context, tenantID string, r io.Reader, max int64) (string, int64, string, error) {
	return s.Get().Put(ctx, tenantID, r, max)
}

// Read 先读当前实现，失败再依次尝试历史实现。
// 没有这一步，切到 S3 之后所有历史本地对象会立刻读不出来。
func (s *Switcher) Read(ctx context.Context, key string) ([]byte, error) {
	s.mu.RLock()
	impls := append([]Storage{s.current}, s.known...)
	s.mu.RUnlock()

	var lastErr error
	for _, impl := range impls {
		data, err := impl.Read(ctx, key)
		if err == nil {
			return data, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("blob: no storage configured")
	}
	return nil, lastErr
}

// Delete 在所有已知实现里尝试删除，避免留下孤儿对象。
func (s *Switcher) Delete(ctx context.Context, key string) error {
	s.mu.RLock()
	impls := append([]Storage{s.current}, s.known...)
	s.mu.RUnlock()

	var lastErr error
	for _, impl := range impls {
		if err := impl.Delete(ctx, key); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	return lastErr
}

func (s *Switcher) Head(ctx context.Context, key string) (int64, error) {
	return s.Get().Head(ctx, key)
}

func (s *Switcher) PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error) {
	return s.Get().PresignPut(ctx, key, ttl)
}
