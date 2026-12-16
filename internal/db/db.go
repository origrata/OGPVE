// Package db membuka SQLite (driver murni Go, tanpa CGO) dan menjalankan migrasi tertanam.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store adalah handle database aplikasi.
type Store struct {
	DB *sql.DB
}

// Open membuka database di path (folder induk dibuat bila perlu), menerapkan pragma,
// lalu menjalankan semua migrasi yang belum diterapkan (urut nama file).
// API dan agent pada node yang sama membuka DB yang sama dan bisa start bersamaan:
// kegagalan sesaat SQLITE_BUSY / balapan migrasi antar-proses di-retry dengan backoff
// singkat (maks ~10 dtk) alih-alih mematikan proses yang kalah start.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("buat folder db %s: %w", dir, err)
		}
	}
	var lastErr error
	for attempt := 0; attempt < 40; attempt++ {
		store, err := openOnce(path)
		if err == nil {
			return store, nil
		}
		lastErr = err
		if !isLockError(err) {
			return nil, err
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil, fmt.Errorf("database selalu terkunci proses lain setelah retry: %w", lastErr)
}

func isLockError(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "SQLITE_BUSY") ||
		strings.Contains(msg, "UNIQUE constraint failed: schema_migrations") ||
		strings.Contains(msg, "duplicate column") // balapan antar-proses; retry melihat migrasi selesai
}

func openOnce(path string) (*Store, error) {
	sqldb, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return nil, fmt.Errorf("buka sqlite %s: %w", path, err)
	}
	sqldb.SetMaxOpenConns(1) // SQLite single-writer; hindari SQLITE_BUSY antar-koneksi
	// busy_timeout harus pertama: pragma lain bisa ikut menunggu kunci proses lain.
	for _, pragma := range []string{
		"PRAGMA busy_timeout=5000",
		"PRAGMA journal_mode=WAL",
		"PRAGMA foreign_keys=ON",
	} {
		if _, err := sqldb.Exec(pragma); err != nil {
			_ = sqldb.Close()
			return nil, fmt.Errorf("%s: %w", pragma, err)
		}
	}
	store := &Store{DB: sqldb}
	if err := store.Migrate(context.Background()); err != nil {
		_ = sqldb.Close()
		return nil, err
	}
	return store, nil
}

// Close menutup koneksi database.
func (s *Store) Close() error { return s.DB.Close() }

// Ping memeriksa database hidup (untuk endpoint /ready).
func (s *Store) Ping(ctx context.Context) error { return s.DB.PingContext(ctx) }

// Migrate menerapkan file migrations/*.sql yang belum tercatat di schema_migrations.
// Seluruh proses dibungkus satu BEGIN IMMEDIATE pada satu koneksi: writer lain
// (proses API/agent yang start bersamaan) ter-serialize oleh kunci tulis SQLite
// + busy_timeout, sehingga cek-versi dan penerapan tidak bisa balapan.
func (s *Store) Migrate(ctx context.Context) error {
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("baca migrasi tertanam: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("pinjam koneksi migrasi: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return fmt.Errorf("BEGIN IMMEDIATE migrasi: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		}
	}()

	if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT (datetime('now')))`); err != nil {
		return fmt.Errorf("buat schema_migrations: %w", err)
	}
	for _, name := range names {
		var count int
		if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, name).Scan(&count); err != nil {
			return fmt.Errorf("cek migrasi %s: %w", name, err)
		}
		if count > 0 {
			continue
		}
		sqlBytes, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("baca %s: %w", name, err)
		}
		if _, err := conn.ExecContext(ctx, string(sqlBytes)); err != nil {
			return fmt.Errorf("jalankan migrasi %s: %w", name, err)
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (?)`, name); err != nil {
			return fmt.Errorf("catat migrasi %s: %w", name, err)
		}
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return fmt.Errorf("commit migrasi: %w", err)
	}
	committed = true
	return nil
}

// UpsertNode mencatat snapshot info node terakhir dari agent (best-effort oleh pemanggil).
func (s *Store) UpsertNode(ctx context.Context, hostname, agentURL, infoJSON string) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO nodes(hostname, agent_url, info_json) VALUES (?, ?, ?)
		ON CONFLICT(hostname) DO UPDATE SET
			agent_url = excluded.agent_url,
			info_json = excluded.info_json,
			last_seen_at = datetime('now'),
			updated_at = datetime('now')`,
		hostname, agentURL, infoJSON)
	return err
}
