-- 0004_storage_vm.sql: storage pool & konten, definisi VM (Fase M4).
-- Menggambar garis yang akan dipakai driver QEMU M5: VM = desired state di DB,
-- status aktual terverifikasi dari QMP oleh agent saat runtime.
CREATE TABLE IF NOT EXISTS storages (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL UNIQUE,
    type       TEXT NOT NULL CHECK (type IN ('dir', 'lvm-thin', 'zfs', 'nfs', 'iscsi', 'rbd')),
    path       TEXT NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS storage_files (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    storage_id  INTEGER NOT NULL REFERENCES storages(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL CHECK (kind IN ('iso', 'import')),
    filename    TEXT NOT NULL,
    size_bytes  INTEGER NOT NULL,
    sha256      TEXT NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE (storage_id, kind, filename)
);

CREATE TABLE IF NOT EXISTS vms (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    vmid         INTEGER NOT NULL UNIQUE,
    name         TEXT NOT NULL UNIQUE,
    node_id      TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'stopped'
                 CHECK (status IN ('stopped', 'running', 'paused')),
    cores        INTEGER NOT NULL DEFAULT 1,
    memory_mb    INTEGER NOT NULL DEFAULT 512,
    machine_type TEXT NOT NULL DEFAULT 'q35',
    bios         TEXT NOT NULL DEFAULT 'seabios' CHECK (bios IN ('seabios', 'ovmf')),
    boot_order   TEXT NOT NULL DEFAULT 'disk',
    template     INTEGER NOT NULL DEFAULT 0,
    user_id      INTEGER REFERENCES users(id),
    created_at   TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at   TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS vm_disks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    vm_id      INTEGER NOT NULL REFERENCES vms(id) ON DELETE CASCADE,
    storage_id INTEGER NOT NULL REFERENCES storages(id),
    bus        TEXT NOT NULL DEFAULT 'virtio' CHECK (bus IN ('virtio', 'scsi', 'ide')),
    position   INTEGER NOT NULL,
    size_gb    INTEGER NOT NULL,
    format     TEXT NOT NULL DEFAULT 'qcow2' CHECK (format IN ('qcow2', 'raw')),
    filename   TEXT NOT NULL,
    cache      TEXT NOT NULL DEFAULT 'none',
    readonly   INTEGER NOT NULL DEFAULT 0,
    UNIQUE (vm_id, bus, position)
);

CREATE TABLE IF NOT EXISTS vm_nics (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    vm_id    INTEGER NOT NULL REFERENCES vms(id) ON DELETE CASCADE,
    model    TEXT NOT NULL DEFAULT 'virtio-net-pci',
    bridge   TEXT NOT NULL DEFAULT 'vmbr0',
    vlan_tag INTEGER,
    mac      TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS vm_cloudinit (
    vm_id      INTEGER PRIMARY KEY REFERENCES vms(id) ON DELETE CASCADE,
    user       TEXT NOT NULL DEFAULT '',
    sshkeys    TEXT NOT NULL DEFAULT '',
    ipconfig   TEXT NOT NULL DEFAULT '',
    nameserver TEXT NOT NULL DEFAULT ''
);
