package middleware

import (
	"container/list"
	"math"
	"net/http"
	"sync"
	"time"

	"dikaricloud/backend/internal/pkg/response"
)

type bucket struct {
	tokens   float64
	lastSeen time.Time
	position *list.Element
}

type RateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]*bucket
	byLastSeen  list.List // oldest IP at the front
	ratePerSec  float64
	burst       float64
	stopCleanup chan struct{}
}

func NewRateLimiter(limitPerMin int, burst int) *RateLimiter {
	if limitPerMin < 1 {
		limitPerMin = 10
	}
	if burst < 1 {
		burst = limitPerMin
	}
	rl := &RateLimiter{
		buckets:     make(map[string]*bucket),
		ratePerSec:  float64(limitPerMin) / 60.0,
		burst:       float64(burst),
		stopCleanup: make(chan struct{}),
	}
	go rl.cleanupLoop()
	return rl
}

func (rl *RateLimiter) Close() {
	select {
	case <-rl.stopCleanup:
	default:
		close(rl.stopCleanup)
	}
}

const maxRateLimitBuckets = 10000

func (rl *RateLimiter) Allow(key string) (bool, int) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()

	b, ok := rl.buckets[key]
	if !ok {
		if len(rl.buckets) >= maxRateLimitBuckets {
			oldest := rl.byLastSeen.Front()
			delete(rl.buckets, rl.byLastSeen.Remove(oldest).(string))
		}
		rl.buckets[key] = &bucket{
			tokens:   rl.burst - 1,
			lastSeen: now,
			position: rl.byLastSeen.PushBack(key),
		}
		return true, 0
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	rl.byLastSeen.MoveToBack(b.position)
	b.lastSeen = now
	b.tokens = math.Min(rl.burst, b.tokens+elapsed*rl.ratePerSec)

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	deficit := 1.0 - b.tokens
	retrySec := int(math.Ceil(deficit / rl.ratePerSec))
	if retrySec < 1 {
		retrySec = 1
	}
	return false, retrySec
}

func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := ClientIP(r)
		allowed, retryAfter := rl.Allow(ip)
		if !allowed {
			response.TooManyRequests(w, retryAfter, "Terlalu banyak percobaan dari alamat IP Anda. Silakan coba lagi sebentar lagi.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (rl *RateLimiter) cleanupLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-rl.stopCleanup:
			return
		case <-ticker.C:
			cutoff := time.Now().Add(-10 * time.Minute)
			rl.mu.Lock()
			for oldest := rl.byLastSeen.Front(); oldest != nil; oldest = rl.byLastSeen.Front() {
				key := oldest.Value.(string)
				if !rl.buckets[key].lastSeen.Before(cutoff) {
					break
				}
				delete(rl.buckets, key)
				rl.byLastSeen.Remove(oldest)
			}
			rl.mu.Unlock()
		}
	}
}
