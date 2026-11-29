package config

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoad(t *testing.T) {
	os.Clearenv()
	cfg := Load()
	assert.Equal(t, "localhost", cfg.DBHost)
	assert.Equal(t, "ledger", cfg.DBUser)
	assert.Equal(t, "8000", cfg.Port)
	assert.False(t, cfg.SLAGuaranteeMode)
	assert.True(t, cfg.StrictCompliance)
	assert.False(t, cfg.EnablePprof)
	assert.Equal(t, float64(5), cfg.RateLimitRPS)
	assert.Equal(t, 10, cfg.RateLimitBurst)

	t.Setenv("DB_HOST", "db.example.com")
	t.Setenv("DB_USER", "admin")
	t.Setenv("PORT", "9000")
	t.Setenv("SLA_GUARANTEE_MODE", "true")
	t.Setenv("STRICT_COMPLIANCE", "false")
	t.Setenv("ENABLE_PPROF", "true")
	t.Setenv("RATE_LIMIT_RPS", "12.5")
	t.Setenv("RATE_LIMIT_BURST", "25")

	cfg = Load()
	assert.Equal(t, "db.example.com", cfg.DBHost)
	assert.Equal(t, "admin", cfg.DBUser)
	assert.Equal(t, "9000", cfg.Port)
	assert.True(t, cfg.SLAGuaranteeMode)
	assert.False(t, cfg.StrictCompliance)
	assert.True(t, cfg.EnablePprof)
	assert.Equal(t, 12.5, cfg.RateLimitRPS)
	assert.Equal(t, 25, cfg.RateLimitBurst)

	// Non-positive or invalid numeric overrides fall back to safe defaults.
	t.Setenv("RATE_LIMIT_RPS", "-3")
	t.Setenv("RATE_LIMIT_BURST", "not-an-int")
	cfg = Load()
	assert.Equal(t, float64(5), cfg.RateLimitRPS)
	assert.Equal(t, 10, cfg.RateLimitBurst)
}
