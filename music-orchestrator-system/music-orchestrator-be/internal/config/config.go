package config

import (
	"os"
	"strconv"
)

type Config struct {
	ServerAddr        string
	DefaultDeviceTok  string
	DefaultAdminUser  string
	DefaultAdminPass  string
	DataFile          string
	QuietStartHour    int
	QuietEndHour      int
	DefaultPollSec    int
	SessionTTLHours   int
}

func Load() *Config {
	return &Config{
		ServerAddr:       getEnv("SERVER_ADDR", ":8090"),
		DefaultDeviceTok: getEnv("DEVICE_API_TOKEN", "dev-token-2026-change-me"),
		DefaultAdminUser: getEnv("ADMIN_USER", "admin"),
		DefaultAdminPass: getEnv("ADMIN_PASS", "admin123"),
		DataFile:         getEnv("DATA_FILE", "data/state.json"),
		QuietStartHour:   getEnvInt("QUIET_START_HOUR", 1),
		QuietEndHour:     getEnvInt("QUIET_END_HOUR", 7),
		DefaultPollSec:   getEnvInt("DEFAULT_POLL_SEC", 6),
		SessionTTLHours:  getEnvInt("SESSION_TTL_HOURS", 24),
	}
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if val := os.Getenv(key); val != "" {
		if i, err := strconv.Atoi(val); err == nil {
			return i
		}
	}
	return fallback
}
