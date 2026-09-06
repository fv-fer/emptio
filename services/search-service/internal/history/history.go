// Package history is the recent-views dedup cache (Redis only). It is NOT
// the recommendation signal — the durable profile lives in Postgres
// (repository package). Losing this cache only costs a re-recommendation.
package history

import (
	"context"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const viewsKeyPrefix = "views:"

// maxViews is the cap on the dedup list per user (most recent N viewed ids).
const maxViews = 100

// viewsTTL refreshes on every push; the cache evaporates after a month of
// inactivity, which is fine — the PG profile survives.
const viewsTTL = 30 * 24 * time.Hour

// PushView prepends a listing id to the user's recent-views list, trims it to
// maxViews, and refreshes the TTL. Earlier occurrences of the same id are
// removed first, so each listing appears at most once and re-viewing an older
// listing simply moves it back to the top (most recent first).
func PushView(ctx context.Context, rdb *goredis.Client, userID, listingID string) error {
	key := viewsKeyPrefix + userID
	pipe := rdb.TxPipeline()
	pipe.LRem(ctx, key, 0, listingID)
	pipe.LPush(ctx, key, listingID)
	pipe.LTrim(ctx, key, 0, maxViews-1)
	pipe.Expire(ctx, key, viewsTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("push view: %w", err)
	}
	return nil
}

// RecentViews returns the user's recently viewed listing ids, most recent
// first. Empty slice when the user has no recent views (or the key expired).
func RecentViews(ctx context.Context, rdb *goredis.Client, userID string) ([]string, error) {
	ids, err := rdb.LRange(ctx, viewsKeyPrefix+userID, 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("recent views: %w", err)
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}
