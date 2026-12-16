-- 0010_backup_schedules.sql: jadwal backup per VM + kepemilikan arsip oleh jadwal (Fase M9).
CREATE TABLE IF NOT EXISTS backup_schedules (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    vm_id       INTEGER NOT NULL REFERENCES vms(id) ON DELETE CASCADE,
    storage_id  INTEGER NOT NULL REFERENCES storages(id),
    cron        TEXT NOT NULL,
    keep        INTEGER NOT NULL DEFAULT 7,
    enabled     INTEGER NOT NULL DEFAULT 1,
    last_run_at TEXT,
    next_run_at TEXT,
    user_id     INTEGER REFERENCES users(id),
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at  TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_schedules_due ON backup_schedules(enabled, next_run_at);

ALTER TABLE backups ADD COLUMN schedule_id INTEGER REFERENCES backup_schedules(id);
