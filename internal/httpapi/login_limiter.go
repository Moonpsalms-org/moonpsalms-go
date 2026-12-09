package httpapi

import (
	"log/slog"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// RateLimitError carries the delay until another login attempt is allowed.
type RateLimitError struct{ RetryAfter time.Duration }

func (e *RateLimitError) Error() string { return "login rate limited" }

type loginAttempts struct {
	times    []time.Time
	lastSeen time.Time
}
type loginLimiter struct {
	mu      sync.Mutex
	entries map[string]loginAttempts
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{entries: make(map[string]loginAttempts)} }

func (l *loginLimiter) allow(ip string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, exists := l.entries[ip]
	if !exists && len(l.entries) >= 4096 {
		oldestIP := ""
		var oldest time.Time
		for key, item := range l.entries {
			if now.Sub(item.lastSeen) >= time.Minute {
				delete(l.entries, key)
				continue
			}
			if oldestIP == "" || item.lastSeen.Before(oldest) {
				oldestIP, oldest = key, item.lastSeen
			}
		}
		if len(l.entries) >= 4096 {
			delete(l.entries, oldestIP)
		}
	}
	active := entry.times[:0]
	for _, stamp := range entry.times {
		if now.Sub(stamp) < time.Minute {
			active = append(active, stamp)
		}
	}
	entry.times = active
	entry.lastSeen = now
	if len(entry.times) >= 10 {
		l.entries[ip] = entry
		return false, time.Minute - now.Sub(entry.times[0])
	}
	entry.times = append(entry.times, now)
	l.entries[ip] = entry
	return true, 0
}

func (l *loginLimiter) middleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		if allowed, retry := l.allow(c.ClientIP(), time.Now()); !allowed {
			WriteError(c, logger, &RateLimitError{RetryAfter: retry})
			return
		}
		c.Next()
	}
}
