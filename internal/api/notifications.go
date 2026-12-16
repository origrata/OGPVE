package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"ogpve/internal/db"
)

// Event webhook yang didukung (hook dengan events="*" cocok semuanya).
var webhookEvents = map[string]bool{
	"task.completed":   true,
	"task.failed":      true,
	"backup.completed": true,
	"backup.failed":    true,
	"*":                true,
}

// eventsForTask menurunkan daftar event dari hasil satu task, spesifik dulu.
func eventsForTask(t db.Task) []string {
	success := t.Status == db.TaskSuccess
	switch {
	case t.Type == "vm.backup" && success:
		return []string{"backup.completed", "task.completed"}
	case t.Type == "vm.backup":
		return []string{"backup.failed", "task.failed"}
	case success:
		return []string{"task.completed"}
	default:
		return []string{"task.failed"}
	}
}

func hookMatches(hook db.NotificationHook, events []string) (string, bool) {
	subscribed := map[string]bool{}
	for _, e := range strings.Split(hook.Events, ",") {
		subscribed[strings.TrimSpace(e)] = true
	}
	for _, ev := range events {
		if subscribed[ev] || subscribed["*"] {
			return ev, true
		}
	}
	return "", false
}

// dispatchOnce mengklaim task selesai yang belum dinotifikasi dan mengirimkannya
// ke hook yang cocok. Satu delivery per hook per task (event paling spesifik).
func (s *Server) dispatchOnce(ctx context.Context) {
	if s.db == nil {
		return
	}
	tasks, err := s.db.ClaimFinishedTasks(ctx, 20)
	if err != nil {
		s.logger.Warn("notifikasi: ambil task selesai gagal", "error", err)
		return
	}
	if len(tasks) == 0 {
		return
	}
	hooks, err := s.db.ListEnabledNotificationHooks(ctx)
	if err != nil {
		s.logger.Warn("notifikasi: ambil hook gagal", "error", err)
		return
	}
	client := &http.Client{Timeout: 10 * time.Second}
	for _, t := range tasks {
		events := eventsForTask(t)
		for _, hook := range hooks {
			event, ok := hookMatches(hook, events)
			if !ok {
				continue
			}
			s.deliver(ctx, client, hook, event, t)
		}
	}
}

func (s *Server) deliver(ctx context.Context, client *http.Client, hook db.NotificationHook, event string, t db.Task) {
	payload := map[string]any{
		"event":     event,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"task": map[string]any{
			"id": t.ID, "type": t.Type, "status": t.Status,
			"error": t.Error, "progress_pct": t.ProgressPct,
			"created_at": t.CreatedAt, "started_at": t.StartedAt, "finished_at": t.FinishedAt,
			"params": json.RawMessage(t.ParamsJSON),
		},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(body))
	statusCode := 0
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	} else {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "OGPVE-Notifier/1")
		req.Header.Set("X-Ogpve-Event", event)
		if hook.Secret != "" {
			mac := hmac.New(sha256.New, []byte(hook.Secret))
			mac.Write(body)
			req.Header.Set("X-Ogpve-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		}
		resp, derr := client.Do(req)
		if derr != nil {
			errMsg = derr.Error()
		} else {
			statusCode = resp.StatusCode
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if statusCode < 200 || statusCode >= 300 {
				errMsg = fmt.Sprintf("receiver membalas HTTP %d", statusCode)
			}
		}
	}
	if err := s.db.RecordDelivery(ctx, db.NotificationDelivery{
		HookID: hook.ID, TaskID: t.ID, Event: event, StatusCode: statusCode, Error: errMsg,
	}); err != nil {
		s.logger.Warn("notifikasi: catat delivery gagal", "hook_id", hook.ID, "error", err)
	}
}

// RunNotificationDispatcher adalah loop dispatcher webhook di proses API.
func (s *Server) RunNotificationDispatcher(ctx context.Context) {
	s.logger.Info("notification dispatcher mulai")
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	s.dispatchOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			s.logger.Info("notification dispatcher berhenti")
			return
		case <-ticker.C:
			s.dispatchOnce(ctx)
		}
	}
}

// --- Handler CRUD hook ---

type hookRequest struct {
	Name    string  `json:"name"`
	URL     string  `json:"url"`
	Events  string  `json:"events,omitempty"`
	Secret  *string `json:"secret,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

func validateHookBody(body hookRequest, requireSecret bool) (events string, err error) {
	if strings.TrimSpace(body.Name) == "" || len(body.Name) > 64 {
		return "", errors.New("nama hook wajib diisi (maks 64 karakter)")
	}
	u, perr := url.Parse(strings.TrimSpace(body.URL))
	if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("url harus http(s)://host yang valid")
	}
	events = strings.TrimSpace(body.Events)
	if events == "" {
		events = "*"
	}
	parts := []string{}
	for _, e := range strings.Split(events, ",") {
		e = strings.TrimSpace(e)
		if !webhookEvents[e] {
			return "", fmt.Errorf("event tidak dikenal: %s (pilihan: task.completed, task.failed, backup.completed, backup.failed, *)", e)
		}
		parts = append(parts, e)
	}
	return strings.Join(parts, ","), nil
}

func parseHookID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("hookId"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "hookId harus bilangan positif")
		return 0, false
	}
	return id, true
}

// handleCreateHook: POST /api/v1/notifications/hooks
func (s *Server) handleCreateHook(w http.ResponseWriter, r *http.Request) {
	var body hookRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	events, verr := validateHookBody(body, false)
	if verr != nil {
		writeError(w, http.StatusBadRequest, "bad_request", verr.Error())
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	secret := ""
	if body.Secret != nil {
		secret = *body.Secret
	}
	created, err := s.db.CreateNotificationHook(r.Context(), db.NotificationHook{
		Name: strings.TrimSpace(body.Name), URL: strings.TrimSpace(body.URL),
		Events: events, Secret: secret, Enabled: enabled, CreatedBy: userIDFrom(r),
	})
	if err != nil {
		s.logger.Error("buat hook notifikasi gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membuat hook")
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// handleListHooks: GET /api/v1/notifications/hooks
func (s *Server) handleListHooks(w http.ResponseWriter, r *http.Request) {
	hooks, err := s.db.ListNotificationHooks(r.Context())
	if err != nil {
		s.logger.Error("list hook gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca hook")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hooks": hooks})
}

// handleUpdateHook: PUT /api/v1/notifications/hooks/{hookId}
// Secret: field absen = pertahankan, string kosong = hapus secret.
func (s *Server) handleUpdateHook(w http.ResponseWriter, r *http.Request) {
	id, ok := parseHookID(w, r)
	if !ok {
		return
	}
	current, err := s.db.GetNotificationHook(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "hook tidak ada")
		return
	}
	var body hookRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "body JSON tidak valid")
		return
	}
	events, verr := validateHookBody(body, false)
	if verr != nil {
		writeError(w, http.StatusBadRequest, "bad_request", verr.Error())
		return
	}
	secret := current.Secret
	if body.Secret != nil {
		secret = *body.Secret
	}
	enabled := current.Enabled
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	current.Name = strings.TrimSpace(body.Name)
	current.URL = strings.TrimSpace(body.URL)
	current.Events = events
	current.Secret = secret
	current.Enabled = enabled
	updated, err := s.db.UpdateNotificationHook(r.Context(), current)
	if err != nil {
		s.logger.Error("update hook gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal mengubah hook")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleDeleteHook: DELETE /api/v1/notifications/hooks/{hookId}
func (s *Server) handleDeleteHook(w http.ResponseWriter, r *http.Request) {
	id, ok := parseHookID(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteNotificationHook(r.Context(), id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "hook tidak ada")
			return
		}
		s.logger.Error("hapus hook gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal menghapus hook")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// handleListDeliveries: GET /api/v1/notifications/deliveries?limit=
func (s *Server) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	deliveries, err := s.db.ListDeliveries(r.Context(), limit)
	if err != nil {
		s.logger.Error("list delivery gagal", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "gagal membaca riwayat pengiriman")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": deliveries})
}
