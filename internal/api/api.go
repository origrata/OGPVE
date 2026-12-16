// Package api menyediakan HTTP handler ogpve-api memakai net/http stdlib (Go ServeMux).
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"ogpve/internal/agent"
	"ogpve/internal/db"
)

// Version aplikasi (diisi manual; rilis nanti dari ldflags).
const Version = "0.1.0-dev"

// Server adalah state handler API.
type Server struct {
	db       *db.Store
	agent    *agent.Client
	agentURL string
	logger   *slog.Logger
}

// NewServer membuat Server; db boleh nil hanya untuk test handler non-DB.
func NewServer(store *db.Store, agentURL string, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{db: store, agent: agent.NewClient(agentURL), agentURL: agentURL, logger: logger}
}

// Handler merakit routing. Pola "GET /path" adalah sintaks ServeMux modern Go.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleRoot)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "component": "ogpve-api", "version": Version})
	})
	mux.HandleFunc("GET /ready", s.handleReady)
	mux.HandleFunc("GET /api/v1/nodes/local/info", s.handleLocalNodeInfo)
	return s.withLogging(mux)
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeError(w, http.StatusNotFound, "not_found", "rute tidak ada")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    "OGPVE",
		"version": Version,
		"links":   []string{"/health", "/ready", "/api/v1/nodes/local/info"},
	})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if s.db != nil {
		if err := s.db.Ping(r.Context()); err != nil {
			writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database tidak siap: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready", "component": "ogpve-api"})
}

// handleLocalNodeInfo mengambil info node dari agent lokal, mencatatnya ke DB (best-effort).
func (s *Server) handleLocalNodeInfo(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	info, err := s.agent.FetchNodeInfo(ctx)
	if err != nil {
		s.logger.Warn("ambil info agent gagal", "agent_url", s.agentURL, "error", err)
		writeError(w, http.StatusBadGateway, "agent_unavailable", "agent node lokal tidak menjawab: "+err.Error())
		return
	}

	if s.db != nil {
		raw, mErr := json.Marshal(info)
		if mErr == nil {
			if uErr := s.db.UpsertNode(ctx, info.Hostname, s.agentURL, string(raw)); uErr != nil {
				s.logger.Warn("simpan info node ke DB gagal", "hostname", info.Hostname, "error", uErr)
			}
		}
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.logger.Info("http", "method", r.Method, "path", r.URL.Path, "status", rec.status, "durasi_ms", time.Since(start).Milliseconds())
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError memakai format error tunggal pondasi: {"error":{"code","message"}}.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{"code": code, "message": message},
	})
}
