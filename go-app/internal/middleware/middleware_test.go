package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

func TestCompassionateRateLimiter(t *testing.T) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), CompassionateRateLimiter(rate.Limit(1), 1))

	w1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/test", nil)
	h.ServeHTTP(w1, req1)
	assert.Equal(t, http.StatusOK, w1.Code)

	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	h.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusTooManyRequests, w2.Code)
	assert.Contains(t, w2.Body.String(), "overflowing")
}

func TestCompassionateRateLimiter_PerClientIsolation(t *testing.T) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), CompassionateRateLimiter(rate.Limit(1), 1))

	// Client A exhausts its bucket.
	reqA1 := httptest.NewRequest(http.MethodGet, "/test", nil)
	reqA1.RemoteAddr = "10.0.0.1:1234"
	wA1 := httptest.NewRecorder()
	h.ServeHTTP(wA1, reqA1)
	assert.Equal(t, http.StatusOK, wA1.Code)

	reqA2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	reqA2.RemoteAddr = "10.0.0.1:1234"
	wA2 := httptest.NewRecorder()
	h.ServeHTTP(wA2, reqA2)
	assert.Equal(t, http.StatusTooManyRequests, wA2.Code)

	// Client B still has its own fresh bucket.
	reqB1 := httptest.NewRequest(http.MethodGet, "/test", nil)
	reqB1.RemoteAddr = "10.0.0.2:5678"
	wB1 := httptest.NewRecorder()
	h.ServeHTTP(wB1, reqB1)
	assert.Equal(t, http.StatusOK, wB1.Code)
}

func TestCompassionateRateLimiter_RefillWithSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}), CompassionateRateLimiter(rate.Limit(1), 1))

		req := func() int {
			r := httptest.NewRequest(http.MethodGet, "/test", nil)
			r.RemoteAddr = "10.0.0.9:1234"
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w.Code
		}

		assert.Equal(t, http.StatusOK, req())
		assert.Equal(t, http.StatusTooManyRequests, req())

		// Advance fake clock inside synctest bubble; zero real wall-clock sleep.
		time.Sleep(1100 * time.Millisecond)
		assert.Equal(t, http.StatusOK, req())
	})
}

func TestRequestID_LoggerAndRecovery(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(telemetry.NewContextHandler(slog.NewJSONHandler(&logBuf, nil)))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /ok", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("GET /panic", func(w http.ResponseWriter, r *http.Request) {
		panic("kaboom")
	})

	h := Chain(mux,
		RequestID(),
		Logger(logger),
		Recovery(logger),
	)

	// Generated request ID when caller omits X-Request-ID.
	w1 := httptest.NewRecorder()
	h.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/ok", nil))
	assert.Equal(t, http.StatusOK, w1.Code)
	generatedID := w1.Header().Get("X-Request-ID")
	assert.NotEmpty(t, generatedID)
	assert.Contains(t, logBuf.String(), generatedID)

	// Preserves caller-supplied X-Request-ID and surfaces it in Recovery JSON.
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/panic", nil)
	req2.Header.Set("X-Request-ID", "req-custom-123")
	h.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusInternalServerError, w2.Code)
	assert.Equal(t, "req-custom-123", w2.Header().Get("X-Request-ID"))

	var errResp map[string]any
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &errResp))
	assert.Equal(t, "req-custom-123", errResp["request_id"])
}

func TestMiddlewareHelpers_ClientIPWriteJSONAndUnwrap(t *testing.T) {
	t.Run("clientIP precedence", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("X-Forwarded-For", "203.0.113.5, 10.0.0.1")
		assert.Equal(t, "203.0.113.5", clientIP(req))

		req2 := httptest.NewRequest(http.MethodGet, "/", nil)
		req2.Header.Set("X-Forwarded-For", "invalid-ip")
		req2.Header.Set("X-Real-IP", "198.51.100.9")
		assert.Equal(t, "198.51.100.9", clientIP(req2))

		req3 := httptest.NewRequest(http.MethodGet, "/", nil)
		req3.RemoteAddr = "192.0.2.7:4444"
		assert.Equal(t, "192.0.2.7", clientIP(req3))

		req4 := httptest.NewRequest(http.MethodGet, "/", nil)
		req4.RemoteAddr = "raw-addr"
		assert.Equal(t, "raw-addr", clientIP(req4))
	})

	t.Run("writeJSON marshal failure", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeJSON(w, http.StatusOK, map[string]any{"bad": make(chan int)})
		assert.Equal(t, http.StatusInternalServerError, w.Code)
		assert.Contains(t, w.Body.String(), "failed to encode response")
	})

	t.Run("statusRecorder and bufferedResponseWriter Write and Unwrap", func(t *testing.T) {
		base := httptest.NewRecorder()
		sr := &statusRecorder{ResponseWriter: base}
		assert.Equal(t, base, sr.Unwrap())
		_, err := sr.Write([]byte("hi"))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, sr.status)

		buf := acquireBuffer()
		defer releaseBuffer(buf)
		bw := &bufferedResponseWriter{ResponseWriter: base, body: buf}
		assert.Equal(t, base, bw.Unwrap())
		_, err = bw.Write([]byte("hello"))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, bw.statusCode)
	})

	t.Run("Logger includes query string", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("ok"))
		}), Logger(logger))

		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/items?page=2", nil))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, logBuf.String(), "/items?page=2")
	})
}
