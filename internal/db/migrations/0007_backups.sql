-- 0007_backups.sql: arsip backup penuh per VM (Fase M6b).
CREATE TABLE IF NOT EXISTS backups (
    id          TEXT PRIMARY KEY,
    vm_id       INTEGER REFERENCES vms(id) ON DELETE SET NULL,
    vmid        INTEGER NOT NULL,
    vm_name     TEXT NOT NULL DEFAULT '',
    storage_id  INTEGER NOT NULL REFERENCES storages(id),
    status      TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'success', 'error')),
    size_bytes  INTEGER NOT NULL DEFAULT 0,
    error_msg   TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    finished_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_backups_vmid ON backups(vmid, created_at);
