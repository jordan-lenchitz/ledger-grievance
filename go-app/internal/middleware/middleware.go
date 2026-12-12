package middleware

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/telemetry"
	"golang.org/x/time/rate"
)

// Middleware wraps an http.Handler with cross-cutting behavior.
type Middleware func(http.Handler) http.Handler

// Chain composes middlewares so mws[0] is the outermost wrapper.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for _, mw := range slices.Backward(mws) {
		if mw != nil {
			h = mw(h)
		}
	}
	return h
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"failed to encode response"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		first = strings.TrimSpace(first)
		if addr, err := netip.ParseAddr(first); err == nil {
			return addr.String()
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		if addr, err := netip.ParseAddr(xri); err == nil {
			return addr.String()
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (sr *statusRecorder) WriteHeader(code int) {
	if !sr.wroteHeader {
		sr.status = code
		sr.wroteHeader = true
		sr.ResponseWriter.WriteHeader(code)
	}
}

func (sr *statusRecorder) Write(b []byte) (int, error) {
	if !sr.wroteHeader {
		sr.WriteHeader(http.StatusOK)
	}
	return sr.ResponseWriter.Write(b)
}

// Unwrap exposes the underlying http.ResponseWriter for http.ResponseController.
func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

const (
	rateLimiterTTL          = 5 * time.Minute
	rateLimiterMaxClients   = 10000
	rateLimiterCleanupEvery = 256
	numRateLimiterShards    = 32
	shardMaxClients         = rateLimiterMaxClients / numRateLimiterShards
)

type clientBucket struct {
	limiter  *rate.Limiter
	lastSeen atomic.Int64 // UnixNano
}

type rateLimiterShard struct {
	mu       sync.RWMutex
	clients  map[string]*clientBucket
	requests atomic.Uint64
}

func shardIndex(key string) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	var h uint32 = offset32
	for i := range len(key) {
		h ^= uint32(key[i])
		h *= prime32
	}
	return h & (numRateLimiterShards - 1)
}

// containsFoldASCII reports whether s contains the lowercase ASCII substring substr,
// performing an allocation-free ASCII case-insensitive scan.
func containsFoldASCII(s, substr string) bool {
	n := len(substr)
	if n == 0 {
		return true
	}
	if n > len(s) {
		return false
	}
	first := substr[0]
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			sc := s[i+j]
			if sc >= 'A' && sc <= 'Z' {
				sc += 'a' - 'A'
			}
			if sc != substr[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// containsFoldASCIIBytes reports whether b contains the lowercase ASCII substring substr
// without allocating.
func containsFoldASCIIBytes(b []byte, substr string) bool {
	n := len(substr)
	if n == 0 {
		return true
	}
	if n > len(b) {
		return false
	}
	first := substr[0]
	limit := len(b) - n
	for i := 0; i <= limit; i++ {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < n; j++ {
			sc := b[i+j]
			if sc >= 'A' && sc <= 'Z' {
				sc += 'a' - 'A'
			}
			if sc != substr[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// CompassionateRateLimiter enforces a per-client IP token bucket with sharded
// bounded lazy cleanup so no single caller can starve the rest of the community.
func CompassionateRateLimiter(r rate.Limit, b int) Middleware {
	var shards [numRateLimiterShards]rateLimiterShard
	for i := range shards {
		shards[i].clients = make(map[string]*clientBucket)
	}

	ttlNanos := rateLimiterTTL.Nanoseconds()

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			key := clientIP(req)
			nowNano := time.Now().UnixNano()
			shard := &shards[shardIndex(key)]

			reqs := shard.requests.Add(1)
			needCleanup := reqs%rateLimiterCleanupEvery == 0

			// Fast path: RLock lookup for existing clients when cleanup isn't due.
			var bucket *clientBucket
			if !needCleanup {
				shard.mu.RLock()
				bucket = shard.clients[key]
				shard.mu.RUnlock()
			}

			if bucket == nil {
				shard.mu.Lock()
				if needCleanup || len(shard.clients) >= shardMaxClients {
					for k, existing := range shard.clients {
						if nowNano-existing.lastSeen.Load() > ttlNanos {
							delete(shard.clients, k)
						}
					}
				}
				bucket = shard.clients[key]
				if bucket == nil {
					if len(shard.clients) >= shardMaxClients {
						var oldestKey string
						var oldestNano int64
						for k, v := range shard.clients {
							ts := v.lastSeen.Load()
							if oldestKey == "" || ts < oldestNano {
								oldestKey = k
								oldestNano = ts
							}
						}
						if oldestKey != "" {
							delete(shard.clients, oldestKey)
						}
					}
					bucket = &clientBucket{limiter: rate.NewLimiter(r, b)}
					shard.clients[key] = bucket
				}
				bucket.lastSeen.Store(nowNano)
				shard.mu.Unlock()
			} else {
				bucket.lastSeen.Store(nowNano)
			}

			if !bucket.limiter.Allow() {
				writeJSON(w, http.StatusTooManyRequests, map[string]any{
					"error": "The community's kindness is currently overflowing! Please wait a moment while we make more room for your beautiful grievance.",
					"path":  req.URL.Path,
				})
				return
			}
			next.ServeHTTP(w, req)
		})
	}
}

// Recovery catches panics in downstream handlers and returns a JSON 500 response.
func Recovery(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					if logger != nil {
						logger.ErrorContext(r.Context(), "panic recovered", "panic", rec, "path", r.URL.Path)
					}
					resp := map[string]any{
						"error": "An unexpected error occurred in the system.",
						"path":  r.URL.Path,
					}
					if reqID := telemetry.RequestIDFromContext(r.Context()); reqID != "" {
						resp["request_id"] = reqID
					}
					writeJSON(w, http.StatusInternalServerError, resp)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// Logger records structured request metadata via slog.InfoContext.
func Logger(logger *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			path := r.URL.Path
			if r.URL.RawQuery != "" {
				path = path + "?" + r.URL.RawQuery
			}

			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)

			if logger != nil {
				logger.InfoContext(r.Context(), "request",
					"status", rec.status,
					"method", r.Method,
					"path", path,
					"ip", clientIP(r),
					"latency", time.Since(start),
					"user-agent", r.UserAgent(),
				)
			}
		})
	}
}

// RequestID ensures every request has an X-Request-ID header and typed context value.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestID := r.Header.Get("X-Request-ID")
			if requestID == "" {
				requestID = uuid.NewString()
			}
			ctx := telemetry.WithRequestID(r.Context(), requestID)
			w.Header().Set("X-Request-ID", requestID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
