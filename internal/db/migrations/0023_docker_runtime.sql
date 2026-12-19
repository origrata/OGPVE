ALTER TABLE containers ADD COLUMN runtime TEXT NOT NULL DEFAULT 'lxc' CHECK (runtime IN ('lxc','docker'));
ALTER TABLE containers ADD COLUMN runtime_id TEXT NOT NULL DEFAULT '';
ALTER TABLE containers ADD COLUMN docker_image TEXT NOT NULL DEFAULT '';
ALTER TABLE containers ADD COLUMN docker_command TEXT NOT NULL DEFAULT '';
ALTER TABLE containers ADD COLUMN docker_env TEXT NOT NULL DEFAULT '';
ALTER TABLE containers ADD COLUMN docker_ports TEXT NOT NULL DEFAULT '';
ALTER TABLE containers ADD COLUMN docker_restart TEXT NOT NULL DEFAULT 'no' CHECK (docker_restart IN ('no','always','unless-stopped','on-failure'));
