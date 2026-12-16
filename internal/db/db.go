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
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("buat folder db %s: %w", dir, err)
		}
	}
	sqldb, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return nil, fmt.Errorf("buka sqlite %s: %w", path, err)
	}
	sqldb.SetMaxOpenConns(1) // SQLite single-writer; hindari SQLITE_BUSY antar-koneksi
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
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
func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT (datetime('now')))`); err != nil {
		return fmt.Errorf("buat schema_migrations: %w", err)
	}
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

	for _, name := range names {
		var count int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, name).Scan(&count); err != nil {
			return fmt.Errorf("cek migrasi %s: %w", name, err)
		}
		if count > 0 {
			continue
		}
		sqlBytes, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("baca %s: %w", name, err)
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("mulai tx %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("jalankan migrasi %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version) VALUES (?)`, name); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("catat migrasi %s: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migrasi %s: %w", name, err)
		}
	}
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
