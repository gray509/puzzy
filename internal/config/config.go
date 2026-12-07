package config

import (
	"os"
	"strings"
)

type Config struct {
	Port      string // env PUZZY_PORT (bare port number, e.g. "8081")
	DBPath    string // env PUZZY_DB_PATH (may carry modernc DSN params, e.g. ?_pragma=foreign_keys(1))
	JWTSecret string // env PUZZY_JWT_SECRET (required — main fails fast if empty)
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func Load() Config {
	return Config{
		Port:      addr(getenv("PUZZY_PORT", "8082")),
		DBPath:    getenv("PUZZY_DB_PATH", "./puzzy.db?_pragma=foreign_keys(1)"),
		JWTSecret: getenv("PUZZY_JWT_SECRET", ""),
	}
}

// addr turns a bare port number like "8081" into a listen address ":8081".
// Values that already contain a host or colon (e.g. "127.0.0.1:8081") pass through.
func addr(port string) string {
	if strings.Contains(port, ":") {
		return port
	}
	return ":" + port
}
