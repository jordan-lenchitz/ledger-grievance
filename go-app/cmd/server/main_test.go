package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRouter_RequestIDSwaggerAndPprofGating(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("pprof disabled by default, swagger embedded, X-Request-ID propagated", func(t *testing.T) {
		cfg := &config.Config{
			EnablePprof:    false,
			RateLimitRPS:   10,
			RateLimitBurst: 10,
		}
		r := newRouter(cfg, logger, func(context.Context) error { return nil }, nil, nil)

		wHealth := httptest.NewRecorder()
		r.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
		assert.Equal(t, http.StatusOK, wHealth.Code)
		assert.NotEmpty(t, wHealth.Header().Get("X-Request-ID"))

		wSwagger := httptest.NewRecorder()
		r.ServeHTTP(wSwagger, httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil))
		assert.Equal(t, http.StatusOK, wSwagger.Code)
		assert.Contains(t, wSwagger.Body.String(), "swagger")

		wPprof := httptest.NewRecorder()
		r.ServeHTTP(wPprof, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
		assert.Equal(t, http.StatusNotFound, wPprof.Code)
	})

	t.Run("pprof enabled when ENABLE_PPROF is true", func(t *testing.T) {
		cfg := &config.Config{
			EnablePprof:    true,
			RateLimitRPS:   10,
			RateLimitBurst: 10,
		}
		r := newRouter(cfg, logger, func(context.Context) error { return nil }, nil, nil)

		wPprof := httptest.NewRecorder()
		r.ServeHTTP(wPprof, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
		assert.Equal(t, http.StatusOK, wPprof.Code)
	})

	t.Run("health endpoint reports unhealthy when db ping fails", func(t *testing.T) {
		cfg := &config.Config{
			RateLimitRPS:   10,
			RateLimitBurst: 10,
		}
		r := newRouter(cfg, logger, func(context.Context) error { return errors.New("connection refused") }, nil, nil)

		wHealth := httptest.NewRecorder()
		r.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
		assert.Equal(t, http.StatusInternalServerError, wHealth.Code)
		assert.Contains(t, wHealth.Body.String(), "unhealthy")
	})
}

func TestConnectDB_CancelsDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()

		// Invalid DSN fails immediately on ping, then waits on backoff timer.
		_, err := connectDBWithBackoff(ctx, "invalid-dsn-for-test", nil, 5, 10*time.Second)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}
