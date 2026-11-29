package feed

import (
	"context"
	"crypto/tls"
	"fmt"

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
	}
	if useTLS {
		opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return &RedisStore{client: redis.NewClient(opts)}
}

// Close closes the Redis client pool.
func (s *RedisStore) Close() error {
	return s.client.Close()
}

// Ping verifies Redis connectivity.
func (s *RedisStore) Ping(ctx context.Context) error {
	return s.client.Ping(ctx).Err()
}

// PushToFeeds prepends postID to each user's feed list and trims to maxLen in a single pipeline.
func (s *RedisStore) PushToFeeds(ctx context.Context, userIDs []string, postID string, maxLen int) error {
	if len(userIDs) == 0 {
		return nil
	}
	pipe := s.client.Pipeline()
	for _, uid := range userIDs {
		key := feedKey(uid)
		pipe.LPush(ctx, key, postID)
		pipe.LTrim(ctx, key, 0, int64(maxLen-1))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis push pipeline: %w", err)
	}
	return nil
}

// ListPostIDs returns up to limit newest post IDs from userID's feed.
func (s *RedisStore) ListPostIDs(ctx context.Context, userID string, limit int) ([]string, error) {
	ids, err := s.client.LRange(ctx, feedKey(userID), 0, int64(limit-1)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis lrange: %w", err)
	}
	return ids, nil
}
