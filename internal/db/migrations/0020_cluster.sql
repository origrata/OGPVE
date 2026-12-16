-- 0020_cluster.sql: fondasi cluster Fase 3 (M17).
-- nodes.enabled: node nonaktif tidak menerima penempatan VM/container baru
-- (task yang sudah terantrekan untuknya tetap menunggu agent-nya).
ALTER TABLE nodes ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1;

-- storages.node_id: pool yang terikat node tertentu (kosong = tidak terikat /
-- diasumsikan terjangkau semua node, mis. storage bersama atau single-node).
ALTER TABLE storages ADD COLUMN node_id TEXT NOT NULL DEFAULT '';
