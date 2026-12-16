-- 0009_containers.sql: definisi LXC container (Fase 2, ADR-0001).
CREATE TABLE IF NOT EXISTS containers (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    ctid          INTEGER NOT NULL UNIQUE,
    name          TEXT NOT NULL UNIQUE,
    node_id       TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'stopped'
                  CHECK (status IN ('stopped', 'running', 'frozen', 'creating')),
    distro        TEXT NOT NULL DEFAULT 'ubuntu',
    release       TEXT NOT NULL DEFAULT '',
    arch          TEXT NOT NULL DEFAULT 'amd64',
    storage_id    INTEGER REFERENCES storages(id),
    cores         INTEGER NOT NULL DEFAULT 1,
    memory_mb     INTEGER NOT NULL DEFAULT 0,
    bridge        TEXT NOT NULL DEFAULT '',
    unprivileged  INTEGER NOT NULL DEFAULT 1,
    user_id       INTEGER REFERENCES users(id),
    created_at    TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at    TEXT NOT NULL DEFAULT (datetime('now'))
);
