package middleware

import (
	"hash/fnv"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

const (
	rateLimiterTTL          = 5 * time.Minute
	rateLimiterMaxClients   = 10000
	rateLimiterCleanupEvery = 256
	numRateLimiterShards    = 32
	shardMaxClients         = rateLimiterMaxClients / numRateLimiterShards
)

type clientBucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type rateLimiterShard struct {
	mu       sync.Mutex
	clients  map[string]*clientBucket
	requests uint64
}

func shardIndex(key string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return h.Sum32() % numRateLimiterShards
}

// CompassionateRateLimiter enforces a per-client IP token bucket with sharded
// bounded lazy cleanup so no single caller can starve the rest of the community.
func CompassionateRateLimiter(r rate.Limit, b int) gin.HandlerFunc {
	var shards [numRateLimiterShards]rateLimiterShard
	for i := range shards {
		shards[i].clients = make(map[string]*clientBucket)
	}

	return func(c *gin.Context) {
		key := c.ClientIP()
		now := time.Now()
		shard := &shards[shardIndex(key)]

		shard.mu.Lock()
		shard.requests++
		if shard.requests%rateLimiterCleanupEvery == 0 || len(shard.clients) >= shardMaxClients {
			for k, bucket := range shard.clients {
				if now.Sub(bucket.lastSeen) > rateLimiterTTL {
					delete(shard.clients, k)
				}
			}
		}

		bucket, exists := shard.clients[key]
		if !exists {
			if len(shard.clients) >= shardMaxClients {
				// Evict the oldest bucket when at hard capacity.
				var oldestKey string
				var oldestTime time.Time
				for k, v := range shard.clients {
					if oldestKey == "" || v.lastSeen.Before(oldestTime) {
						oldestKey = k
						oldestTime = v.lastSeen
					}
				}
				if oldestKey != "" {
					delete(shard.clients, oldestKey)
				}
			}
			bucket = &clientBucket{limiter: rate.NewLimiter(r, b)}
			shard.clients[key] = bucket
		}
		bucket.lastSeen = now
		allowed := bucket.limiter.Allow()
		shard.mu.Unlock()

		if !allowed {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error": "The community's kindness is currently overflowing! Please wait a moment while we make more room for your beautiful grievance.",
				"path":  c.Request.URL.Path,
			})
			return
		}
		c.Next()
	}
}

func Logger(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		raw := c.Request.URL.RawQuery
		c.Next()
		if raw != "" {
			path = path + "?" + raw
		}
		logger.Info("request",
			"request_id", c.GetString("RequestID"),
			"status", c.Writer.Status(),
			"method", c.Request.Method,
			"path", path,
			"ip", c.ClientIP(),
			"latency", time.Since(start),
			"user-agent", c.Request.UserAgent(),
		)
	}
}

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := c.Request.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = uuid.New().String()
		}
		c.Set("RequestID", requestID)
		c.Writer.Header().Set("X-Request-ID", requestID)
		c.Next()
	}
}

func ErrorHandler() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if len(c.Errors) > 0 {
			resp := gin.H{
				"error": "An unexpected error occurred in the system.",
				"path":  c.Request.URL.Path,
			}
			if requestID := c.GetString("RequestID"); requestID != "" {
				resp["request_id"] = requestID
			}
			c.JSON(http.StatusInternalServerError, resp)
		}
	}
}
