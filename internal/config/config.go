// Package config memuat konfigurasi proses dari environment (flag CLI menimpa di main).
package config

import (
	"os"
	"strings"
)

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// APIConfig adalah konfigurasi ogpve-api.
type APIConfig struct {
	Listen   string
	DBPath   string
	AgentURL string
}

// APIDefaults membaca default API dari environment OGPVE_*.
func APIDefaults() APIConfig {
	return APIConfig{
		Listen:   env("OGPVE_API_LISTEN", "127.0.0.1:8080"),
		DBPath:   env("OGPVE_DB_PATH", "data/ogpve.db"),
		AgentURL: env("OGPVE_AGENT_URL", "http://127.0.0.1:8081"),
	}
}

// AgentConfig adalah konfigurasi ogpve-agent.
type AgentConfig struct {
	Listen    string
	ScopeFile string
	DiskPath  string
}

// AgentDefaults membaca default agent dari environment OGPVE_*.
func AgentDefaults() AgentConfig {
	return AgentConfig{
		Listen:    env("OGPVE_AGENT_LISTEN", "127.0.0.1:8081"),
		ScopeFile: env("OGPVE_CVE_SCOPE", "scripts/cve/ogpve-packages.txt"),
		DiskPath:  env("OGPVE_DISK_PATH", "/"),
	}
}
