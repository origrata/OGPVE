// Package task menjalankan pekerjaan asinkron dari tabel tasks (pondasi §9):
// worker agent men-claim task queued, mengeksekusinya dengan handler terdaftar,
// menulis progres + log berekor, dan menyelesaikan statusnya. Pembatalan bersifat
// kooperatif: API memasang flag, worker meneruskannya sebagai context cancel.
package task

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"ogpve/internal/db"
)

// Context adalah konteks eksekusi satu task untuk handler.
type Context struct {
	ctx   context.Context
	store *db.Store
	task  db.Task
}

// Task mengembalikan task yang sedang dieksekusi.
func (c *Context) Task() db.Task { return c.task }

// Ctx context Go dari task ini (ter-cancel bila pembatalan diminta).
func (c *Context) Ctx() context.Context { return c.ctx }

// Log menulis satu baris log level info.
func (c *Context) Log(format string, args ...any) {
	_ = c.store.AppendTaskLog(c.ctx, c.task.ID, "info", fmt.Sprintf(format, args...))
}

// LogLevel menulis log dengan level eksplisit ("warn", "error", ...).
func (c *Context) LogLevel(level, format string, args ...any) {
	_ = c.store.AppendTaskLog(c.ctx, c.task.ID, level, fmt.Sprintf(format, args...))
}

// Progress memperbarui persentase 0–100.
func (c *Context) Progress(pct int) {
	_ = c.store.UpdateTaskProgress(c.ctx, c.task.ID, pct)
}

// Handler mengeksekusi satu tipe task. Error -> status error; ctx ter-cancel -> cancelled.
type Handler func(tc *Context) error

// Worker adalah loop polling pekerjaan agent.
type Worker struct {
	Store        *db.Store
	Handlers     map[string]Handler
	NodeID       string // hostname node ini; "" berarti ambil task tanpa node_id saja juga boleh
	PollInterval time.Duration
	Logger       *slog.Logger
}

// NewID membuat id task gaya UPID: UPID:<node>:<unix>:<acak>:<tipe>.
func NewID(node, taskType string) string {
	node = strings.ReplaceAll(node, ":", "-")
	if node == "" {
		node = "local"
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("UPID:%s:%d:%s:%s", node, time.Now().Unix(), hex.EncodeToString(b), taskType)
}

// Run berjalan sampai ctx induk dibatalkan (SIGTERM dari main agent).
func (w *Worker) Run(ctx context.Context) {
	interval := w.PollInterval
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	logger := w.logger()
	if stale, err := w.Store.FailStaleRunningTasks(ctx, w.NodeID); err != nil {
		logger.Warn("gagal membersihkan task basi saat start", "error", err)
	} else if stale > 0 {
		logger.Warn("task basi dari run sebelumnya ditandai error", "count", stale)
	}
	logger.Info("task worker mulai", "node_id", w.NodeID, "handlers", len(w.Handlers))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		w.pollOnce(ctx)
		select {
		case <-ctx.Done():
			logger.Info("task worker berhenti")
			return
		case <-ticker.C:
		}
	}
}

func (w *Worker) logger() *slog.Logger {
	if w.Logger != nil {
		return w.Logger
	}
	return slog.Default()
}

// pollOnce meng-claim (maksimal satu) task lalu mengeksekusinya sampai selesai.
func (w *Worker) pollOnce(ctx context.Context) {
	claimed, ok, err := w.Store.ClaimNextTask(ctx, w.NodeID)
	if err != nil {
		w.logger().Warn("claim task gagal", "error", err)
		return
	}
	if !ok {
		return
	}
	w.execute(ctx, claimed)
}

func (w *Worker) execute(parent context.Context, claimed db.Task) {
	logger := w.logger()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	// Penerus flag cancel dari DB -> context.
	go func() {
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if req, err := w.Store.IsCancelRequested(ctx, claimed.ID); err == nil && req {
					cancel()
					return
				}
			}
		}
	}()

	tc := &Context{ctx: ctx, store: w.Store, task: claimed}
	handler, known := w.Handlers[claimed.Type]
	start := time.Now()
	logger.Info("task mulai", "id", claimed.ID, "type", claimed.Type)

	var runErr error
	if !known {
		runErr = fmt.Errorf("tidak ada handler untuk tipe %s di worker ini", claimed.Type)
	} else {
		runErr = handler(tc)
	}
	dur := time.Since(start).Round(time.Millisecond)

	switch {
	case ctx.Err() != nil && parent.Err() == nil:
		// context task ter-cancel lewat flag DB (parent masih hidup)
		_ = w.Store.FinishTask(context.Background(), claimed.ID, db.TaskCancelled, "dibatalkan oleh pengguna")
		_ = w.Store.AppendTaskLog(context.Background(), claimed.ID, "warn", "task dibatalkan")
		logger.Info("task cancelled", "id", claimed.ID, "durasi", dur.String())
	case runErr != nil:
		_ = w.Store.FinishTask(context.Background(), claimed.ID, db.TaskError, runErr.Error())
		_ = w.Store.AppendTaskLog(context.Background(), claimed.ID, "error", runErr.Error())
		logger.Warn("task error", "id", claimed.ID, "type", claimed.Type, "durasi", dur.String(), "error", runErr)
	default:
		_ = w.Store.FinishTask(context.Background(), claimed.ID, db.TaskSuccess, "")
		logger.Info("task selesai", "id", claimed.ID, "type", claimed.Type, "durasi", dur.String())
	}
}
