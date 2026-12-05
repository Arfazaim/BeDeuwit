package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/handler"
)

const (
	defaultEvictionThreshold = 4096
	maxAuthPeekBytes         = 16 << 10 // 16 KiB cap when peeking email field
)

type windowBucket struct {
	count   int
	resetAt time.Time
}

// KeyRateLimiter implements a concurrency-safe fixed-window rate limiter keyed by arbitrary string (IP or email).
type KeyRateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	now     func() time.Time
	buckets map[string]windowBucket
}

// NewKeyRateLimiter constructs a KeyRateLimiter allowing at most limit requests per window per key.
func NewKeyRateLimiter(limit int, window time.Duration, now func() time.Time) *KeyRateLimiter {
	if now == nil {
		now = time.Now
	}
	return &KeyRateLimiter{
		limit:   limit,
		window:  window,
		now:     now,
		buckets: make(map[string]windowBucket),
	}
}

// Allow consumes one permit for key and reports whether it is within the rate limit, returning retry-after seconds when rejected.
func (l *KeyRateLimiter) Allow(key string) (allowed bool, retryAfterSec int) {
	if l == nil || l.limit <= 0 || l.window <= 0 {
		return true, 0
	}

	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) >= defaultEvictionThreshold {
		for k, b := range l.buckets {
			if !now.Before(b.resetAt) {
				delete(l.buckets, k)
			}
		}
	}

	b, exists := l.buckets[key]
	if !exists || !now.Before(b.resetAt) {
		l.buckets[key] = windowBucket{
			count:   1,
			resetAt: now.Add(l.window),
		}
		return true, 0
	}

	if b.count >= l.limit {
		sec := int(b.resetAt.Sub(now).Seconds())
		if sec < 1 {
			sec = 1
		}
		return false, sec
	}

	b.count++
	l.buckets[key] = b
	return true, 0
}

type emailProbe struct {
	Email string `json:"email"`
}

// AuthRateLimit enforces strict per-IP and per-email rate limits on /auth/* endpoints per AGENTS.md §8.
func AuthRateLimit(ipLimiter, emailLimiter *KeyRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		if ipLimiter != nil {
			if ok, retrySec := ipLimiter.Allow("ip:" + c.ClientIP()); !ok {
				c.Header("Retry-After", strconv.Itoa(retrySec))
				handler.RespondError(c, apperror.RateLimited("Too many authentication attempts, please try again later"))
				return
			}
		}

		if emailLimiter != nil && c.Request.Method == http.MethodPost && c.Request.Body != nil {
			email, ok := peekNormalizedEmail(c)
			if !ok {
				return
			}
			if email != "" {
				if allowed, retrySec := emailLimiter.Allow("email:" + email); !allowed {
					c.Header("Retry-After", strconv.Itoa(retrySec))
					handler.RespondError(c, apperror.RateLimited("Too many authentication attempts for this account, please try again later"))
					return
				}
			}
		}

		c.Next()
	}
}

func peekNormalizedEmail(c *gin.Context) (string, bool) {
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxAuthPeekBytes+1))
	if err != nil {
		handler.RespondError(c, err)
		return "", false
	}
	if len(raw) > maxAuthPeekBytes {
		handler.RespondError(c, apperror.PayloadTooLarge("Request payload exceeds maximum allowed size"))
		return "", false
	}

	c.Request.Body = io.NopCloser(bytes.NewReader(raw))

	var probe emailProbe
	if err := json.Unmarshal(raw, &probe); err != nil {
		return "", true
	}
	return strings.ToLower(strings.TrimSpace(probe.Email)), true
}

// UserRateLimit enforces per-authenticated-user rate limits on expensive endpoints such as /receipts/scan.
func UserRateLimit(limiter *KeyRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		if limiter == nil {
			c.Next()
			return
		}
		userID, ok := handler.AuthenticatedUserID(c)
		if !ok {
			handler.RespondError(c, apperror.Unauthenticated("Authentication required"))
			return
		}
		if allowed, retrySec := limiter.Allow("user:" + userID.String()); !allowed {
			c.Header("Retry-After", strconv.Itoa(retrySec))
			handler.RespondError(c, apperror.RateLimited("Scan rate limit exceeded, please try again shortly"))
			return
		}
		c.Next()
	}
}
