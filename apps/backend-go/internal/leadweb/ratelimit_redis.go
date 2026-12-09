package leadweb

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisRateLimiter is a distributed per-domain sliding-window limiter shared
// across worker replicas. On Redis failure it fails open (allows the request)
// so discovery keeps moving; the process-local RateLimiter still applies when
// wired as L1 by callers that compose both.
type RedisRateLimiter struct {
	rdb    *redis.Client
	prefix string
	local  *RateLimiter
}

// NewRedisRateLimiter returns a Redis-backed limiter with an optional local L1.
func NewRedisRateLimiter(rdb *redis.Client) *RedisRateLimiter {
	return &RedisRateLimiter{rdb: rdb, prefix: "leadweb:rl:", local: NewRateLimiter()}
}

// Acquire waits for a token for domain (or returns ErrCircuitBreakerTripped).
func (l *RedisRateLimiter) Acquire(ctx context.Context, domain string) error {
	if l == nil {
		return nil
	}
	if l.local != nil {
		if err := l.local.Acquire(ctx, domain); err != nil {
			return err
		}
	}
	if l.rdb == nil {
		return nil
	}
	rpm := defaultRPM
	for _, d := range domainLimits {
		if domain == d.domain || strings.HasSuffix(domain, "."+d.domain) {
			rpm = d.rpm
			break
		}
	}
	key := l.prefix + domain
	window := time.Minute
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		n, err := l.rdb.Incr(rctx, key).Result()
		if err == nil && n == 1 {
			_ = l.rdb.Expire(rctx, key, window).Err()
		}
		cancel()
		if err != nil {
			return nil // fail open
		}
		if int(n) <= rpm {
			return nil
		}
		// Soft wait then retry; also decrement to avoid permanent lockout on burst.
		rctx2, cancel2 := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = l.rdb.Decr(rctx2, key).Err()
		cancel2()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// ReportFailure trips the local breaker; Redis does not persist breaker state.
func (l *RedisRateLimiter) ReportFailure(domain string) {
	if l != nil && l.local != nil {
		l.local.ReportFailure(domain)
	}
}

// ReportSuccess clears local failure counters.
func (l *RedisRateLimiter) ReportSuccess(domain string) {
	if l != nil && l.local != nil {
		l.local.ReportSuccess(domain)
	}
}

// IsBlocked reports whether the local breaker is open for domain.
func (l *RedisRateLimiter) IsBlocked(domain string) bool {
	if l == nil || l.local == nil {
		return false
	}
	return l.local.IsBlocked(domain)
}

// Stats returns local limiter stats (Redis counters are not exported).
func (l *RedisRateLimiter) Stats() LimiterStats {
	if l == nil || l.local == nil {
		return LimiterStats{}
	}
	return l.local.Stats()
}

// String keeps diagnostics free of Redis URLs/credentials.
func (l *RedisRateLimiter) String() string {
	return fmt.Sprintf("RedisRateLimiter{local:%v}", l != nil && l.local != nil)
}
