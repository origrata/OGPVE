-- 0005_disk_source.sql: asal disk hasil import (storage_files.id), nullable untuk disk kosong.
ALTER TABLE vm_disks ADD COLUMN source_file_id INTEGER REFERENCES storage_files(id);
