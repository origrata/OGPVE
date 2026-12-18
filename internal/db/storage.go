package db

import (
	"context"
	"database/sql"
	"errors"
)

// Storage adalah satu storage pool (saat ini hanya tipe 'dir' yang bisa dibuat via API).
type Storage struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Path      string `json:"path"`
	Enabled   bool   `json:"enabled"`
	NodeID    string `json:"node_id,omitempty"` // terikat node ini; kosong = tidak terikat
	CreatedAt string `json:"created_at"`
}

const storageColumns = `id, name, type, path, enabled, node_id, created_at`

// StorageFile adalah konten terdaftar di storage (ISO hasil upload / disk import).
type StorageFile struct {
	ID        int64  `json:"id"`
	StorageID int64  `json:"storage_id"`
	Kind      string `json:"kind"`
	Filename  string `json:"filename"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	CreatedAt string `json:"created_at"`
}

func scanStorage(row interface{ Scan(dest ...any) error }) (Storage, error) {
	var s Storage
	var enabled int
	err := row.Scan(&s.ID, &s.Name, &s.Type, &s.Path, &enabled, &s.NodeID, &s.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Storage{}, ErrNotFound
	}
	s.Enabled = enabled != 0
	return s, err
}

// CreateStorage membuat pool baru.
func (s *Store) CreateStorage(ctx context.Context, name, typ, path string) (Storage, error) {
	return s.CreateStorageWithNode(ctx, name, typ, path, "")
}

// CreateStorageWithNode membuat pool baru yang terikat nodeID (kosong = tidak terikat).
func (s *Store) CreateStorageWithNode(ctx context.Context, name, typ, path, nodeID string) (Storage, error) {
	res, err := s.DB.ExecContext(ctx, `INSERT INTO storages(name, type, path, node_id) VALUES (?, ?, ?, ?)`, name, typ, path, nodeID)
	if err != nil {
		return Storage{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Storage{}, err
	}
	return s.GetStorage(ctx, id)
}

// ListStorages mengurutkan berdasarkan nama.
func (s *Store) ListStorages(ctx context.Context) ([]Storage, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+storageColumns+` FROM storages ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Storage{}
	for rows.Next() {
		st, err := scanStorage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// GetStorage mengambil satu pool.
func (s *Store) GetStorage(ctx context.Context, id int64) (Storage, error) {
	return scanStorage(s.DB.QueryRowContext(ctx,
		`SELECT `+storageColumns+` FROM storages WHERE id = ?`, id))
}

// DeleteStorage menghapus pool kosong (tanpa disk VM dan tanpa konten).
func (s *Store) DeleteStorage(ctx context.Context, id int64) error {
	var refs int
	err := s.DB.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM vm_disks WHERE storage_id = ?) + (SELECT COUNT(*) FROM storage_files WHERE storage_id = ?)`, id, id).Scan(&refs)
	if err != nil {
		return err
	}
	if refs > 0 {
		return errors.New("storage masih direferensikan disk/konten")
	}
	_, err = s.DB.ExecContext(ctx, `DELETE FROM storages WHERE id = ?`, id)
	return err
}

func scanStorageFile(row interface{ Scan(dest ...any) error }) (StorageFile, error) {
	var f StorageFile
	err := row.Scan(&f.ID, &f.StorageID, &f.Kind, &f.Filename, &f.SizeBytes, &f.SHA256, &f.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return StorageFile{}, ErrNotFound
	}
	return f, err
}

const storageFileColumns = `id, storage_id, kind, filename, size_bytes, sha256, created_at`

// AddStorageFile mendaftarkan konten yang sudah ditulis ke disk.
func (s *Store) AddStorageFile(ctx context.Context, f StorageFile) (StorageFile, error) {
	res, err := s.DB.ExecContext(ctx,
		`INSERT INTO storage_files(storage_id, kind, filename, size_bytes, sha256) VALUES (?, ?, ?, ?, ?)`,
		f.StorageID, f.Kind, f.Filename, f.SizeBytes, f.SHA256)
	if err != nil {
		return StorageFile{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return StorageFile{}, err
	}
	return s.GetStorageFile(ctx, id)
}

// ListStorageFiles memuat konten satu storage (kind="" = semua).
func (s *Store) ListStorageFiles(ctx context.Context, storageID int64, kind string) ([]StorageFile, error) {
	query := `SELECT ` + storageFileColumns + ` FROM storage_files WHERE storage_id = ?`
	args := []any{storageID}
	if kind != "" {
		query += ` AND kind = ?`
		args = append(args, kind)
	}
	query += ` ORDER BY filename`
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StorageFile{}
	for rows.Next() {
		f, err := scanStorageFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GetStorageFile mengambil satu konten.
func (s *Store) GetStorageFile(ctx context.Context, id int64) (StorageFile, error) {
	return scanStorageFile(s.DB.QueryRowContext(ctx,
		`SELECT `+storageFileColumns+` FROM storage_files WHERE id = ?`, id))
}

// ErrStorageFileInUse menandai berkas konten yang masih dirujuk disk VM
// sebagai media langsung (ISO CD-ROM), sehingga tidak boleh dihapus.
var ErrStorageFileInUse = errors.New("berkas konten masih dipakai disk VM")

// DeleteStorageFile menghapus baris konten (pemanggil menghapus berkasnya).
// Master import hanya provenans bagi salinan disk VM: putuskan tautannya.
// ISO yang masih tertaut sebagai CD-ROM disk ditolak (ErrStorageFileInUse).
func (s *Store) DeleteStorageFile(ctx context.Context, id int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var kind string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM storage_files WHERE id = ?`, id).Scan(&kind); err != nil {
		return err
	}
	if kind == "iso" {
		var refs int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM vm_disks WHERE source_file_id = ?`, id).Scan(&refs); err != nil {
			return err
		}
		if refs > 0 {
			return ErrStorageFileInUse
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE vm_disks SET source_file_id = NULL WHERE source_file_id = ?`, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM storage_files WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
