package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"ogpve/internal/auth"
	"ogpve/internal/authz"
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
		s.audit(r.Context(), nil, req.Username, "auth.login", req.Username, "failure", remoteIP(r))
		// Pesan sama untuk user-tidak-ada dan password-salah (tidak membocorkan yang mana).
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "username atau kata sandi salah")
		return
	}
	if s.limiter != nil {
		s.limiter.success(key)
	}

	// User dengan MFA aktif: kata sandi benar baru membuka langkah kedua.
	if user.MFAEnabled {
		if !s.mfaKeyOr503(w) {
			return
		}
		rawChallenge, err := auth.GenerateToken()
		if err != nil {
			s.logger.Error("buat challenge MFA gagal", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "gagal membuat tantangan MFA")
			return
		}
		if err := s.db.CreateMFAChallenge(r.Context(), auth.HashToken(rawChallenge), user.ID, time.Now().Add(mfaChallengeTTL)); err != nil {
			s.logger.Error("simpan challenge MFA gagal", "error", err)
			writeError(w, http.StatusInternalServerError, "internal", "gagal membuat tantangan MFA")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"mfa_required": true,
			"challenge_id": rawChallenge,
			"user":         map[string]any{"username": user.Username, "role": user.Role},
		})
		return
	}
	if err := s.createSessionCookie(w, r, user); err != nil {
		s.logger.Error("simpan sesi gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat sesi")
		return
	}
	s.logger.Info("login berhasil", "username", user.Username)
	uid := user.ID
	s.audit(r.Context(), &uid, user.Username, "auth.login", user.Username, "success", remoteIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"user": user.ToPublic()})
}

// handleLogout: POST /api/v1/auth/logout (wajib auth) — hapus sesi + cookie.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(SessionCookie); err == nil && s.db != nil {
		if err := s.db.DeleteSession(r.Context(), auth.HashToken(cookie.Value)); err != nil {
			s.logger.Warn("hapus sesi gagal", "error", err)
		}
	}
	if user := currentUser(r); user != nil {
		uid := user.ID
		s.audit(r.Context(), &uid, user.Username, "auth.logout", user.Username, "success", remoteIP(r))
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

// authenticate memeriksa token Bearer (otomasi) atau cookie sesi (browser);
// menulis respons error dan false bila gagal. Header Authorization yang ada
// tapi tidak valid selalu gagal — tidak diam-diam jatuh ke cookie.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (db.UserRecord, bool) {
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database tidak tersedia")
		return db.UserRecord{}, false
	}
	if header := r.Header.Get("Authorization"); header != "" {
		parts := strings.Fields(header)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			writeError(w, http.StatusUnauthorized, "invalid_token", "header Authorization tidak valid")
			return db.UserRecord{}, false
		}
		tokenHash := auth.HashToken(parts[1])
		rec, err := s.db.GetAPITokenByHash(r.Context(), tokenHash)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid_token", "token API tidak valid")
			return db.UserRecord{}, false
		}
		if rec.ExpiresAt != nil {
			if exp, perr := time.Parse(time.RFC3339, *rec.ExpiresAt); perr == nil && time.Now().After(exp) {
				writeError(w, http.StatusUnauthorized, "token_expired", "token API sudah kedaluwarsa")
				return db.UserRecord{}, false
			}
		}
		user, err := s.db.UserByID(r.Context(), rec.UserID)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "invalid_token", "pemilik token tidak ditemukan")
			return db.UserRecord{}, false
		}
		// sentuh last_used_at secara ter-throttle (maks 1x per 5 menit per token)
		shouldTouch := rec.LastUsedAt == nil
		if !shouldTouch {
			if last, perr := time.Parse("2006-01-02 15:04:05", *rec.LastUsedAt); perr == nil && time.Since(last) > 5*time.Minute {
				shouldTouch = true
			}
		}
		if shouldTouch {
			_ = s.db.TouchAPIToken(r.Context(), rec.ID)
		}
		return user, true
	}
	cookie, err := r.Cookie(SessionCookie)
	if err != nil || cookie.Value == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "login diperlukan")
		return db.UserRecord{}, false
	}
	user, err := s.db.SessionUser(r.Context(), auth.HashToken(cookie.Value))
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sesi tidak valid atau kedaluwarsa")
		return db.UserRecord{}, false
	}
	return user, true
}

// requireAuth membungkus handler: tanpa cookie sesi valid -> 401.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.authenticate(w, r)
		if !ok {
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, user)
		next(w, r.WithContext(ctx))
	}
}

// requirePrivilege seperti requireAuth, ditambah pemeriksaan role/privilege (403)
// dan pencatatan audit untuk semua request mutasi (non-GET) yang terproteksi.
func (s *Server) requirePrivilege(priv authz.Privilege, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.authenticate(w, r)
		if !ok {
			return
		}
		if !authz.Has(user.Role, priv) {
			// Role global tidak cukup: periksa grant ACL per-path milik user ini.
			grants, gerr := s.aclGrantsForUser(r.Context(), user.ID)
			if gerr != nil {
				s.logger.Error("periksa ACL gagal", "error", gerr)
				writeError(w, http.StatusInternalServerError, "internal", "gagal memeriksa ACL")
				return
			}
			if !authz.EffectiveHas(user.Role, grants, priv, deriveObjectPath(r)) {
				uid := user.ID
				s.audit(r.Context(), &uid, user.Username, auditPattern(r), r.URL.Path, "failure", remoteIP(r))
				writeError(w, http.StatusForbidden, "forbidden", "role "+user.Role+" tidak memiliki privilege "+string(priv)+" pada path ini")
				return
			}
		}
		ctx := context.WithValue(r.Context(), userCtxKey, user)
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next(w, r.WithContext(ctx))
			return
		}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next(rec, r.WithContext(ctx))
		result := "success"
		if rec.status >= 400 {
			result = "failure"
		}
		action := auditPattern(r) // pola ServeMux sudah memuat metode, mis. "POST /api/v1/vms"
		uid := user.ID
		s.audit(r.Context(), &uid, user.Username, action, r.URL.Path, result, remoteIP(r))
	}
}

// aclGrantsForUser memuat grant ACL user ini ditambah grant semua group-nya.
func (s *Server) aclGrantsForUser(ctx context.Context, userID int64) ([]authz.Grant, error) {
	entries, err := s.db.ListACLForSubject(ctx, "user", userID)
	if err != nil {
		return nil, err
	}
	out := make([]authz.Grant, 0, len(entries))
	for _, e := range entries {
		out = append(out, authz.Grant{Path: e.Path, Role: e.Role})
	}
	groupIDs, err := s.db.ListGroupIDsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, gid := range groupIDs {
		groupEntries, err := s.db.ListACLForSubject(ctx, "group", gid)
		if err != nil {
			return nil, err
		}
		for _, e := range groupEntries {
			out = append(out, authz.Grant{Path: e.Path, Role: e.Role})
		}
	}
	return out, nil
}

// deriveObjectPath menurunkan path objek ACL dari URL API:
// /api/v1/vms/100/... -> /vms/100 ; /api/v1/storages/2/... -> /storage/2 ;
// /api/v1/containers/200 -> /containers/200 ; lainnya -> /<segmen-pertama>.
func deriveObjectPath(r *http.Request) string {
	parts := strings.FieldsFunc(r.URL.Path, func(c rune) bool { return c == '/' })
	// parts: ["api","v1", head, id?, ...]
	if len(parts) < 3 {
		return "/"
	}
	head := parts[2]
	if head == "storages" {
		head = "storage"
	}
	if len(parts) >= 4 && parts[3] != "" {
		return "/" + head + "/" + parts[3]
	}
	return "/" + head
}

// auditPattern memakai pola route ServeMux bila tersedia (mis. /api/v1/vms/{vmid}).
func auditPattern(r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return r.URL.Path
}

// remoteIP mengekstrak IP klien dari RemoteAddr.
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// audit mencatat satu kejadian (best-effort: kegagalan hanya di-log).
func (s *Server) audit(ctx context.Context, userID *int64, username, action, target, result, ip string) {
	if s.db == nil {
		return
	}
	if err := s.db.InsertAudit(ctx, db.AuditEntry{
		UserID: userID, Username: username, Action: action, Target: target, Result: result, IP: ip,
	}); err != nil {
		s.logger.Warn("simpan audit gagal", "action", action, "error", err)
	}
}

// currentUser mengambil user dari context yang dipasang requireAuth.
func currentUser(r *http.Request) *db.UserRecord {
	if u, ok := r.Context().Value(userCtxKey).(db.UserRecord); ok {
		return &u
	}
	return nil
}
