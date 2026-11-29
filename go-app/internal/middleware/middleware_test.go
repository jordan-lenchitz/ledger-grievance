package middleware

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

func TestCompassionateRateLimiter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(CompassionateRateLimiter(rate.Limit(1), 1))

	r.GET("/test", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	w1 := httptest.NewRecorder()
	req1, _ := http.NewRequest(http.MethodGet, "/test", nil)
	r.ServeHTTP(w1, req1)
	assert.Equal(t, http.StatusOK, w1.Code)

	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest(http.MethodGet, "/test", nil)
	r.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusTooManyRequests, w2.Code)
	assert.Contains(t, w2.Body.String(), "overflowing")
}

func TestCompassionateRateLimiter_PerClientIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(CompassionateRateLimiter(rate.Limit(1), 1))

	r.GET("/test", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	// Client A exhausts its bucket.
	reqA1 := httptest.NewRequest(http.MethodGet, "/test", nil)
	reqA1.RemoteAddr = "10.0.0.1:1234"
	wA1 := httptest.NewRecorder()
	r.ServeHTTP(wA1, reqA1)
	assert.Equal(t, http.StatusOK, wA1.Code)

	reqA2 := httptest.NewRequest(http.MethodGet, "/test", nil)
	reqA2.RemoteAddr = "10.0.0.1:1234"
	wA2 := httptest.NewRecorder()
	r.ServeHTTP(wA2, reqA2)
	assert.Equal(t, http.StatusTooManyRequests, wA2.Code)

	// Client B still has its own fresh bucket.
	reqB1 := httptest.NewRequest(http.MethodGet, "/test", nil)
	reqB1.RemoteAddr = "10.0.0.2:5678"
	wB1 := httptest.NewRecorder()
	r.ServeHTTP(wB1, reqB1)
	assert.Equal(t, http.StatusOK, wB1.Code)
}

func TestRequestID_LoggerAndErrorHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	r := gin.New()
	r.Use(RequestID())
	r.Use(Logger(logger))
	r.Use(ErrorHandler())
	r.GET("/ok", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/boom", func(c *gin.Context) {
		_ = c.Error(errors.New("kaboom"))
	})

	// Generated request ID when caller omits X-Request-ID.
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/ok", nil))
	assert.Equal(t, http.StatusOK, w1.Code)
	generatedID := w1.Header().Get("X-Request-ID")
	assert.NotEmpty(t, generatedID)
	assert.Contains(t, logBuf.String(), generatedID)

	// Preserves caller-supplied X-Request-ID and surfaces it in ErrorHandler JSON.
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/boom", nil)
	req2.Header.Set("X-Request-ID", "req-custom-123")
	r.ServeHTTP(w2, req2)
	assert.Equal(t, http.StatusInternalServerError, w2.Code)
	assert.Equal(t, "req-custom-123", w2.Header().Get("X-Request-ID"))

	var errResp map[string]any
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &errResp))
	assert.Equal(t, "req-custom-123", errResp["request_id"])
}
