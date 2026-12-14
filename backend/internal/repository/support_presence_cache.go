package repository

import (
	"context"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// Allow a minute of jitter beyond the customer's two-minute heartbeat.
const supportPresenceTTL = 3 * time.Minute

type supportPresenceCache struct {
	rdb *redis.Client
}

func NewSupportPresenceCache(rdb *redis.Client) service.SupportPresenceCache {
	return &supportPresenceCache{rdb: rdb}
}

func supportPresenceKey(userID int64) string {
	return "support:online:" + strconv.FormatInt(userID, 10)
}

func (c *supportPresenceCache) Touch(ctx context.Context, userID int64) error {
	return c.rdb.Set(ctx, supportPresenceKey(userID), "1", supportPresenceTTL).Err()
}

func (c *supportPresenceCache) Online(ctx context.Context, userID int64) (bool, error) {
	count, err := c.rdb.Exists(ctx, supportPresenceKey(userID)).Result()
	return count > 0, err
}
