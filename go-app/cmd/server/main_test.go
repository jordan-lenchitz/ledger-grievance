package main

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jordan-lenchitz/ledger-grievance/go-app/internal/config"
	"github.com/stretchr/testify/assert"
)

func TestNewRouter_RequestIDAndPprofGating(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("pprof disabled by default and X-Request-ID propagated", func(t *testing.T) {
		cfg := &config.Config{
			EnablePprof:    false,
			RateLimitRPS:   10,
			RateLimitBurst: 10,
		}
		r := newRouter(cfg, logger, func() error { return nil }, nil, nil)

		wHealth := httptest.NewRecorder()
		r.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
		assert.Equal(t, http.StatusOK, wHealth.Code)
		assert.NotEmpty(t, wHealth.Header().Get("X-Request-ID"))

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
		r := newRouter(cfg, logger, func() error { return nil }, nil, nil)

		wPprof := httptest.NewRecorder()
		r.ServeHTTP(wPprof, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
		assert.Equal(t, http.StatusOK, wPprof.Code)
	})

	t.Run("health endpoint reports unhealthy when db ping fails", func(t *testing.T) {
		cfg := &config.Config{
			RateLimitRPS:   10,
			RateLimitBurst: 10,
		}
		r := newRouter(cfg, logger, func() error { return errors.New("connection refused") }, nil, nil)

		wHealth := httptest.NewRecorder()
		r.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
		assert.Equal(t, http.StatusInternalServerError, wHealth.Code)
		assert.Contains(t, wHealth.Body.String(), "unhealthy")
	})
}
