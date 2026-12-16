-- 0019_ct_snapshots.sql: snapshot LXC container (paritas VM snapshot, M8 lanjutan).
-- Nama publik pilihan user dipetakan ke nama snap LXC (snap0, snap1, ...) yang
-- dibuat lxc-snapshot secara otomatis di <container>/snaps/.
CREATE TABLE IF NOT EXISTS ct_snapshots (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ct_id       INTEGER NOT NULL REFERENCES containers(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    lxc_name    TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE (ct_id, name),
    UNIQUE (ct_id, lxc_name)
);
