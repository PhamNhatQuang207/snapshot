package feed

import (
	"context"
	"crypto/tls"
	"fmt"
	"time"

	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
)

// RedisStore is the production Store backed by Redis (local Redis or AWS ElastiCache).
type RedisStore struct {
	client *redis.Client
}

// NewRedisStore creates a RedisStore pointing at addr. Set useTLS=true for AWS ElastiCache encryption in transit.
func NewRedisStore(addr string, useTLS bool) *RedisStore {
	opts := &redis.Options{
		Addr: addr,
		// By default, go-redis ignores the context's deadline while reading and writing. A slow
		// Redis could then run past the consumer's 10-second limit and delay shutdown.
		ContextTimeoutEnabled: true,
	}
	if useTLS {
		opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	client := redis.NewClient(opts)
	// A span per Redis command inside a trace (not the /readyz ping). It only fails for client
	// types other than *redis.Client.
	_ = redisotel.InstrumentTracing(client, redisotel.WithTracerProvider(telemetry.ChildSpansOnly()))
	return &RedisStore{client: client}
}

// Close closes the Redis client pool.
func (s *RedisStore) Close() error {
	return s.client.Close()
}

// Ping verifies Redis connectivity.
func (s *RedisStore) Ping(ctx context.Context) error {
	return s.client.Ping(ctx).Err()
}

// AddToFeeds adds postID to each user's feed and keeps the newest maxLen posts, all in one pipeline.
//
// Each feed is a sorted set: the post ID is the member and its creation time is the score. Adding
// a post again changes nothing, and a late post goes in its proper place. Scores are microseconds:
// they match Postgres's precision, and a Redis score (a float64) holds them exactly.
func (s *RedisStore) AddToFeeds(ctx context.Context, userIDs []string, postID string, createdAt time.Time, maxLen int) error {
	if len(userIDs) == 0 {
		return nil
	}
	pipe := s.client.Pipeline()
	for _, uid := range userIDs {
		key := feedKey(uid)
		pipe.ZAdd(ctx, key, redis.Z{Score: float64(createdAt.UnixMicro()), Member: postID})
		pipe.ZRemRangeByRank(ctx, key, 0, int64(-(maxLen + 1))) // rank 0 is the oldest
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis feed pipeline: %w", err)
	}
	return nil
}

// ListPostIDs returns up to limit post IDs from userID's feed, newest first.
func (s *RedisStore) ListPostIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	ids, err := s.client.ZRevRange(ctx, feedKey(userID), 0, int64(limit-1)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis zrevrange: %w", err)
	}
	return ids, nil
}
