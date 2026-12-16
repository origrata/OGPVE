-- 0014_acl.sql: grant ACL per-path (Fase M12 lanjutan, pondasi §13).
-- subject_type 'user' adalah satu-satunya yang didukung v1; kolom disiapkan
-- untuk subject 'group' pada iterasi berikutnya.
CREATE TABLE IF NOT EXISTS acl_entries (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    subject_type TEXT NOT NULL DEFAULT 'user' CHECK (subject_type IN ('user', 'group')),
    subject_id   INTEGER NOT NULL,
    path         TEXT NOT NULL,
    role         TEXT NOT NULL,
    created_by   INTEGER REFERENCES users(id),
    created_at   TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE (subject_type, subject_id, path, role)
);
