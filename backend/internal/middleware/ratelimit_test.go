package middleware

import (
	"strconv"
	"testing"
)

func TestRateLimiterEvictsLeastRecentlyUsed(t *testing.T) {
	limiter := NewRateLimiter(1, 1)
	defer limiter.Close()
	for i := 0; i < maxRateLimitBuckets; i++ {
		limiter.Allow(strconv.Itoa(i))
	}
	if ok, _ := limiter.Allow("0"); ok {
		t.Fatal("second request should use the existing bucket")
	}
	limiter.Allow("new")
	if len(limiter.buckets) != maxRateLimitBuckets || limiter.byLastSeen.Len() != maxRateLimitBuckets {
		t.Fatal("bucket count exceeded the limit")
	}
	if limiter.buckets["1"] != nil || limiter.buckets["0"] == nil {
		t.Fatal("expected to evict the least recently used bucket")
	}
	if ok, retry := limiter.Allow("0"); ok || retry <= 0 {
		t.Fatal("eviction reset an active rate limit")
	}
}
