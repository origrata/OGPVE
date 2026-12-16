-- 0016_firewall.sql: firewall dasar per-VM (Fase 2 lanjutan).
ALTER TABLE vms ADD COLUMN firewall_enabled INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS vm_firewall_rules (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    vm_id      INTEGER NOT NULL REFERENCES vms(id) ON DELETE CASCADE,
    direction  TEXT NOT NULL CHECK (direction IN ('in', 'out')),
    action     TEXT NOT NULL CHECK (action IN ('accept', 'drop')),
    protocol   TEXT NOT NULL DEFAULT 'all' CHECK (protocol IN ('all', 'tcp', 'udp', 'icmp')),
    source     TEXT NOT NULL DEFAULT '',
    dest_port  TEXT NOT NULL DEFAULT '',
    comment    TEXT NOT NULL DEFAULT '',
    position   INTEGER NOT NULL DEFAULT 0,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE INDEX IF NOT EXISTS idx_fw_rules_vm ON vm_firewall_rules(vm_id, position, id);
