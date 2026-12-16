package db

import (
	"context"
	"database/sql"
	"errors"
)

// Node adalah satu node cluster yang terdaftar (agent-nya melaporkan diri
// lewat UpsertNode saat start + heartbeat; admin juga bisa mendaftarkan
// secara manual lewat API).
type Node struct {
	ID         int64  `json:"id"`
	Hostname   string `json:"hostname"` // identitas node yang dipakai tasks.node_id & vms.node_id
	AgentURL   string `json:"agent_url"`
	InfoJSON   string `json:"info_json,omitempty"`
	Enabled    bool   `json:"enabled"`
	LastSeenAt string `json:"last_seen_at"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

const nodeColumns = `id, hostname, agent_url, info_json, enabled, last_seen_at, created_at, updated_at`

func scanNode(row interface{ Scan(dest ...any) error }) (Node, error) {
	var n Node
	var enabled int
	err := row.Scan(&n.ID, &n.Hostname, &n.AgentURL, &n.InfoJSON, &enabled, &n.LastSeenAt, &n.CreatedAt, &n.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrNotFound
	}
	n.Enabled = enabled != 0
	return n, err
}

// TouchNode memperbarui last_seen (+info bila diberikan) satu node yang sudah
// terdaftar; URL tidak diubah. Dipakai heartbeat agent & probe refresh API.
func (s *Store) TouchNode(ctx context.Context, hostname, infoJSON string) error {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE nodes SET last_seen_at = datetime('now'), updated_at = datetime('now'),
			info_json = CASE WHEN ? <> '' THEN ? ELSE info_json END
		WHERE hostname = ?`, infoJSON, infoJSON, hostname)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListNodes memuat semua node urut hostname.
func (s *Store) ListNodes(ctx context.Context) ([]Node, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+nodeColumns+` FROM nodes ORDER BY hostname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// GetNode mengambil satu node berdasarkan hostname.
func (s *Store) GetNode(ctx context.Context, hostname string) (Node, error) {
	return scanNode(s.DB.QueryRowContext(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE hostname = ?`, hostname))
}

// SetNodeEnabled mengaktifkan/menonaktifkan node.
func (s *Store) SetNodeEnabled(ctx context.Context, hostname string, enabled bool) (Node, error) {
	res, err := s.DB.ExecContext(ctx,
		`UPDATE nodes SET enabled = ?, updated_at = datetime('now') WHERE hostname = ?`, boolToInt(enabled), hostname)
	if err != nil {
		return Node{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Node{}, ErrNotFound
	}
	return s.GetNode(ctx, hostname)
}

// CountWorkloadsOnNode menghitung VM + container yang ditempatkan pada node.
func (s *Store) CountWorkloadsOnNode(ctx context.Context, hostname string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `
		SELECT (SELECT COUNT(*) FROM vms WHERE node_id = ?) + (SELECT COUNT(*) FROM containers WHERE node_id = ?)`,
		hostname, hostname).Scan(&n)
	return n, err
}

// DeleteNode menghapus registrasi node (pemanggil memastikan tidak ada
// workload yang masih ditempatkan di sana).
func (s *Store) DeleteNode(ctx context.Context, hostname string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM nodes WHERE hostname = ?`, hostname)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
