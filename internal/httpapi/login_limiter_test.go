package httpapi

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLoginLimiterWindowAndCapacity(t *testing.T) {
	l := newLoginLimiter()
	now := time.Unix(100, 0)
	for range 10 {
		if ok, _ := l.allow("one", now); !ok {
			t.Fatal("initial ten attempts must be allowed")
		}
	}
	if ok, retry := l.allow("one", now.Add(30*time.Second)); ok || retry != 30*time.Second {
		t.Fatalf("window: got allowed=%t retry=%v, want false and 30s", ok, retry)
	}
	if ok, _ := l.allow("one", now.Add(time.Minute)); !ok {
		t.Fatal("attempt must be allowed after oldest timestamp expires")
	}

	evict := newLoginLimiter()
	evict.allow("oldest-ip", now)
	for i := range 4095 {
		evict.allow(fmt.Sprintf("ip-%d", i), now.Add(time.Second))
	}
	if len(evict.entries) != 4096 {
		t.Fatalf("filled entries: got %d, want 4096", len(evict.entries))
	}
	evict.allow("newest-ip", now.Add(2*time.Second))
	if len(evict.entries) != 4096 {
		t.Fatalf("entries after eviction: got %d, want 4096", len(evict.entries))
	}
	if _, exists := evict.entries["oldest-ip"]; exists {
		t.Fatal("oldest-ip was not evicted when capacity was full")
	}
	if _, exists := evict.entries["newest-ip"]; !exists {
		t.Fatal("newest-ip was not recorded after eviction")
	}
	evict.allow("after-expiry", now.Add(2*time.Minute))
	if len(evict.entries) != 1 {
		t.Fatalf("expired entries: got %d, want 1", len(evict.entries))
	}
	if msg := (&RateLimitError{RetryAfter: time.Second}).Error(); msg == "" {
		t.Fatal("RateLimitError.Error(): got empty string, want non-empty message")
	}
}

func TestLoginLimiterConcurrent(t *testing.T) {
	l := newLoginLimiter()
	now := time.Unix(100, 0)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if ok, _ := l.allow("same", now); ok {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if got := allowed.Load(); got != 10 {
		t.Fatalf("concurrent allowed attempts: got %d, want 10", got)
	}
}
