-- 0021_cloudinit_password_dns.sql: kata sandi user cloud-init dan domain DNS (search).
ALTER TABLE vm_cloudinit ADD COLUMN password TEXT NOT NULL DEFAULT '';
ALTER TABLE vm_cloudinit ADD COLUMN dns_domain TEXT NOT NULL DEFAULT '';
