-- 0011_guest_info.sql: cache info guest-agent (IP/hostname/OS) + daftar paket cloud-init.
CREATE TABLE IF NOT EXISTS vm_guest_info (
    vmid       INTEGER PRIMARY KEY,
    hostname   TEXT NOT NULL DEFAULT '',
    os_name    TEXT NOT NULL DEFAULT '',
    ips_json   TEXT NOT NULL DEFAULT '[]',
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

ALTER TABLE vm_cloudinit ADD COLUMN packages TEXT NOT NULL DEFAULT '';
