-- 0008_metrics.sql: metrik time-series per VM (Fase M7, polling agent 10 dtk).
-- Disk bytes adalah counter kumulatif QMP; laju (B/s) dihitung collector dari delta.
CREATE TABLE IF NOT EXISTS vm_metrics (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    vmid            INTEGER NOT NULL,
    ts              TEXT NOT NULL,
    cpu_percent     REAL NOT NULL DEFAULT 0,
    mem_rss_bytes   INTEGER NOT NULL DEFAULT 0,
    mem_guest_bytes INTEGER NOT NULL DEFAULT 0,
    disk_read_bytes INTEGER NOT NULL DEFAULT 0,
    disk_write_bytes INTEGER NOT NULL DEFAULT 0,
    disk_read_bps   REAL NOT NULL DEFAULT 0,
    disk_write_bps  REAL NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_vm_metrics_vmid_ts ON vm_metrics(vmid, ts);
