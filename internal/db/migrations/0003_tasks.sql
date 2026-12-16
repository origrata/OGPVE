-- 0003_tasks.sql: sistem task asinkron (Fase M3, pondasi §9).
-- Resource lock dijamin index unik parsial: satu resource_key hanya boleh punya
-- satu task aktif (queued/running) dalam satu waktu.
CREATE TABLE IF NOT EXISTS tasks (
    id              TEXT PRIMARY KEY,
    type            TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'queued'
                    CHECK (status IN ('queued', 'running', 'success', 'error', 'cancelled')),
    user_id         INTEGER REFERENCES users(id),
    node_id         TEXT,
    resource_key    TEXT,
    params_json     TEXT NOT NULL DEFAULT '{}',
    progress_pct    INTEGER NOT NULL DEFAULT 0,
    error_msg       TEXT NOT NULL DEFAULT '',
    cancel_requested INTEGER NOT NULL DEFAULT 0,
    created_at      TEXT NOT NULL DEFAULT (datetime('now')),
    started_at      TEXT,
    finished_at     TEXT
);

CREATE INDEX IF NOT EXISTS idx_tasks_status_created ON tasks(status, created_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_tasks_resource_active
    ON tasks(resource_key)
    WHERE resource_key IS NOT NULL AND status IN ('queued', 'running');

CREATE TABLE IF NOT EXISTS task_logs (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    ts      TEXT NOT NULL DEFAULT (datetime('now')),
    level   TEXT NOT NULL DEFAULT 'info',
    message TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_task_logs_task ON task_logs(task_id, id);
