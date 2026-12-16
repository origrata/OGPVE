-- 0017_notifications.sql: webhook notifikasi + catatan pengiriman (Fase 2 lanjutan).
CREATE TABLE IF NOT EXISTS notification_hooks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    url        TEXT NOT NULL,
    events     TEXT NOT NULL DEFAULT '*',
    secret     TEXT NOT NULL DEFAULT '',
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_by INTEGER REFERENCES users(id),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS notification_deliveries (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    hook_id    INTEGER NOT NULL REFERENCES notification_hooks(id) ON DELETE CASCADE,
    task_id    TEXT NOT NULL DEFAULT '',
    event      TEXT NOT NULL,
    status_code INTEGER NOT NULL DEFAULT 0,
    error_msg  TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_deliveries_created ON notification_deliveries(created_at);

ALTER TABLE tasks ADD COLUMN notified_at TEXT;
