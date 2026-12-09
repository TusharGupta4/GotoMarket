package leadweb

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisResultCache stores search hits in Redis so api/worker replicas share
// cache entries. Falls back silently (miss) on Redis errors.
type RedisResultCache struct {
	rdb      *redis.Client
	ttl      time.Duration
	emptyTTL time.Duration
	prefix   string
	local    *Cache // optional L1
}

// NewRedisResultCache wraps Redis with an optional in-process L1 LRU.
func NewRedisResultCache(rdb *redis.Client, ttl, emptyTTL time.Duration, maxLocal int) *RedisResultCache {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if emptyTTL <= 0 {
		emptyTTL = time.Minute
	}
	c := &RedisResultCache{rdb: rdb, ttl: ttl, emptyTTL: emptyTTL, prefix: "leadweb:search:"}
	if maxLocal > 0 {
		c.local = NewCache(ttl, emptyTTL, maxLocal)
	}
	return c
}

func (c *RedisResultCache) key(k string) string { return c.prefix + k }

func (c *RedisResultCache) Get(key string) ([]Hit, bool) {
	if c == nil || c.rdb == nil {
		return nil, false
	}
	if c.local != nil {
		if hits, ok := c.local.Get(key); ok {
			return hits, true
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	raw, err := c.rdb.Get(ctx, c.key(key)).Bytes()
	if err != nil {
		return nil, false
	}
	var hits []Hit
	if json.Unmarshal(raw, &hits) != nil {
		return nil, false
	}
	if c.local != nil {
		c.local.Put(key, hits, len(hits) == 0)
	}
	return hits, true
}

func (c *RedisResultCache) Put(key string, hits []Hit, empty bool) {
	if c == nil || c.rdb == nil {
		return
	}
	if c.local != nil {
		c.local.Put(key, hits, empty)
	}
	ttl := c.ttl
	if empty {
		ttl = c.emptyTTL
	}
	b, err := json.Marshal(hits)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = c.rdb.Set(ctx, c.key(key), b, ttl).Err()
}
