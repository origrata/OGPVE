-- 0006_snapshots.sql: snapshot internal qcow2 per VM (Fase M6a).
CREATE TABLE IF NOT EXISTS vm_snapshots (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    vm_id       INTEGER NOT NULL REFERENCES vms(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE (vm_id, name)
);
