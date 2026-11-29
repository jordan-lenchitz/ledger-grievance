package config

import (
	"os"
	"strconv"
)

type Config struct {
	DBHost           string
	DBPort           string
	DBUser           string
	DBPassword       string
	DBName           string
	Port             string
	LogLevel         string
	SLAGuaranteeMode bool
	StrictCompliance bool
	EnablePprof      bool
	RateLimitRPS     float64
	RateLimitBurst   int
}

func Load() *Config {
	return &Config{
		DBHost:           getEnv("DB_HOST", "localhost"),
		DBPort:           getEnv("DB_PORT", "3306"),
		DBUser:           getEnv("DB_USER", "ledger"),
		DBPassword:       getEnv("DB_PASSWORD", "ledgerpass"),
		DBName:           getEnv("DB_NAME", "grievance_ledger"),
		Port:             getEnv("PORT", "8000"),
		LogLevel:         getEnv("LOG_LEVEL", "info"),
		SLAGuaranteeMode: getEnv("SLA_GUARANTEE_MODE", "false") == "true",
		StrictCompliance: getEnv("STRICT_COMPLIANCE", "true") == "true",
		EnablePprof:      getEnv("ENABLE_PPROF", "false") == "true",
		RateLimitRPS:     getEnvFloat("RATE_LIMIT_RPS", 5),
		RateLimitBurst:   getEnvInt("RATE_LIMIT_BURST", 10),
	}
}

func getEnv(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func getEnvFloat(key string, fallback float64) float64 {
	if value, ok := os.LookupEnv(key); ok {
		if parsed, err := strconv.ParseFloat(value, 64); err == nil && parsed > 0 {
			return parsed
		}
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if value, ok := os.LookupEnv(key); ok {
		if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 {
			return parsed
		}
	}
	return fallback
}
