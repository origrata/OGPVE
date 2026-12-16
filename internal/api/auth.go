package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"ogpve/internal/auth"
	"ogpve/internal/db"
)

// SessionCookie adalah nama cookie sesi login.
const SessionCookie = "ogpve_session"

const sessionTTL = 24 * time.Hour

type ctxKey string

const userCtxKey ctxKey = "user"

// loginLimiter adalah throttle login sederhana per (IP+username) di memori proses.
// Cukup untuk M2 single-instance; versi cluster memakai store bersama (menyusul).
type loginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*attempt
}

type attempt struct {
	fails       int
	lockedUntil time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{attempts: map[string]*attempt{}}
}

func (l *loginLimiter) locked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.attempts[key]
	return a != nil && time.Now().Before(a.lockedUntil)
}

func (l *loginLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.attempts[key]
	if a == nil {
		a = &attempt{}
		l.attempts[key] = a
	}
	a.fails++
	if a.fails >= 5 {
		a.lockedUntil = time.Now().Add(15 * time.Minute)
		a.fails = 0
	}
}

func (l *loginLimiter) success(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleLogin: POST /api/v1/auth/login {username,password} -> cookie sesi + user publik.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database tidak tersedia")
		return
	}
	var req loginRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	key := r.RemoteAddr + "|" + strings.ToLower(req.Username)
	if s.limiter != nil && s.limiter.locked(key) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "terlalu banyak percobaan login; coba lagi nanti")
		return
	}

	user, err := s.db.UserByUsername(r.Context(), req.Username)
	if err != nil || !auth.VerifyPassword(req.Password, user.PasswordHash) {
		if s.limiter != nil {
			s.limiter.fail(key)
		}
		if errors.Is(err, db.ErrNotFound) {
			s.logger.Warn("login gagal: user tidak ada", "username", req.Username)
		}
		// Pesan sama untuk user-tidak-ada dan password-salah (tidak membocorkan yang mana).
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "username atau kata sandi salah")
		return
	}
	if s.limiter != nil {
		s.limiter.success(key)
	}

	rawToken, err := auth.GenerateToken()
	if err != nil {
		s.logger.Error("buat token gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat sesi")
		return
	}
	if err := s.db.CreateSession(r.Context(), auth.HashToken(rawToken), user.ID, time.Now().Add(sessionTTL)); err != nil {
		s.logger.Error("simpan sesi gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat sesi")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    rawToken,
		Path:     "/",
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteLaxMode,
	})
	s.logger.Info("login berhasil", "username", user.Username)
	writeJSON(w, http.StatusOK, map[string]any{"user": user.ToPublic()})
}

// handleLogout: POST /api/v1/auth/logout (wajib auth) — hapus sesi + cookie.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(SessionCookie); err == nil && s.db != nil {
		if err := s.db.DeleteSession(r.Context(), auth.HashToken(cookie.Value)); err != nil {
			s.logger.Warn("hapus sesi gagal", "error", err)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"status": "logged_out"})
}

// handleMe: GET /api/v1/auth/me (wajib auth oleh requireAuth).
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "login diperlukan")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user.ToPublic()})
}

// requireAuth membungkus handler: tanpa cookie sesi valid -> 401.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.db == nil {
			writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database tidak tersedia")
			return
		}
		cookie, err := r.Cookie(SessionCookie)
		if err != nil || cookie.Value == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "login diperlukan")
			return
		}
		user, err := s.db.SessionUser(r.Context(), auth.HashToken(cookie.Value))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "sesi tidak valid atau kedaluwarsa")
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, user)
		next(w, r.WithContext(ctx))
	}
}

// currentUser mengambil user dari context yang dipasang requireAuth.
func currentUser(r *http.Request) *db.UserRecord {
	if u, ok := r.Context().Value(userCtxKey).(db.UserRecord); ok {
		return &u
	}
	return nil
}
