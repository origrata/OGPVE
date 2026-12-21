-- 0025_nic_hostfwd.sql: port-forward TCP host->guest per NIC.
-- Hanya berlaku di mode jaringan user (SLiRP); bind selalu ke 127.0.0.1 host
-- (localhost-only) demi keamanan — layanan VM tidak terekspos ke LAN.
ALTER TABLE vm_nics ADD COLUMN hostfwd TEXT NOT NULL DEFAULT '';