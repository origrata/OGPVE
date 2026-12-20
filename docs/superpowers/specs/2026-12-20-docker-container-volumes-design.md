# Desain: Volume/bind mount untuk container Docker

**Tanggal:** 2026-12-20 · **Status:** Disetujui (owner: "lanjutkan sesuai rekomendasi anda" 2026-12-20 — scope bind mount; named volumes = backlog)
**Konteks:** Owner menemukan "config storage disk untuk container belum ada". Fakta: `dockdrv.CreateContainer` tidak punya parameter volume (HostConfig.Binds tidak ter-wire); DB `containers` punya `storage_id` (LXC rootfs) + field `docker_image/command/env/ports/restart` — tanpa volume docker; rootfs container Docker bersifat sementara (hilang saat destroy). Bind mount = satu-satunya jalur persistensi data yang realistis (ala PVE bind mount).

## Goals

1. Kolom `docker_volumes` (migrasi `0024_docker_volumes.sql`, gaya persis 0023: `ALTER TABLE containers ADD COLUMN docker_volumes TEXT NOT NULL DEFAULT '';`).
2. `dockdrv.ParseVolumes(s) ([]string, error)` — baris `host:container[:ro|rw]` → bind spec Docker; validasi ketat (path absolut; bagian >3 = error "path tidak boleh mengandung ':'"; mode lain = error; `rw` dinormalkan ke bentuk 2-bagian).
3. `dockdrv.CreateContainer(..., binds []string)` → `HostConfig.Binds` bila non-kosong; SEMUA pemanggil + test yang ada diperbarui (compiler memaksa).
4. API `validateDockerCreate`: + cek `dockdrv.ParseVolumes` (pola persis ParsePorts baris 418).
5. Agent `docker_containers.go:86`: parse `c.DockerVolumes` → teruskan binds; error parse = task gagal dengan pesan jelas.
6. UI `ContainersView`: field "Volume (bind mount)" (textarea, pola env/ports) di tab Docker modal Buat Container + catatan rootfs sementara; payload `docker_volumes`; reset pasca-sukses; panel detail: baris "Volume" untuk runtime docker.

## Non-goals

- **Named volumes** (`docker volume create` + kelola volume) — backlog keputusan owner.
- **Kuota disk per-container** — tidak didukung native docker.io di ext4 (option `size` hanya overlay2-di-atas-XFS+pquota); stated jujur, bukan celah.
- Edit container yang sudah ada — create-only (konsisten dengan field docker lain; backlog).
- Perubahan jalur LXC (`storage_id` rootfs tetap apa adanya).

## Konstraksi

- Pola mengikuti field docker existing: teks mentah di DB/baris API, diparse di batas driver; validasi API memanggil parser yang sama (satu sumber kebenaran).
- Sintaks bind: `host:container` atau `host:container:ro` (`rw` opsional, dinormalkan hilang). Path HARUS absolut (/docker mensyaratkan; validasi dini = pesan jelas, bukan error daemon). `:` di dalam path tidak didukung — batasan sintaks Docker itu sendiri; error jujur.
- Container existing: migrasi default `''` → nol dampak; parse `''` → `nil, nil` (tanpa Binds — body create tidak berubah untuk kasus lama).
- CreateContainer berubah signature → seluruh pemanggil di-update (dockdrv handler agent + test fake-daemon).

## Desain — lapis

1. `internal/db/migrations/0024_docker_volumes.sql`: satu ALTER (gaya 0023).
2. `internal/db/container.go`: `Container.DockerVolumes` + `NewContainer.DockerVolumes` (setelah DockerRestart); `containerColumns` + INSERT kolom/nilai + `scanContainer` — semua menambah `docker_volumes` di posisi akhir (pola positional Scan).
3. `internal/dockdrv/docker.go`: `ParseVolumes` (mirip `ParsePorts` baris 494-522: split baris, trim, skip kosong, split ":", validasi bagian, absolut-check `strings.HasPrefix(x, "/")`, mode ro/rw); `CreateContainer` parameter `binds []string` ditambahkan di akhir → `if len(binds) > 0 { hc["Binds"] = binds }`.
4. `internal/api/containers.go` `validateDockerCreate`: setelah cek ParsePorts → `if _, err := dockdrv.ParseVolumes(in.DockerVolumes); err != nil { return err }`.
5. `internal/hypervisor/docker_containers.go` (~baris 86): `binds, err := dockdrv.ParseVolumes(c.DockerVolumes)`; error → `fail(...)`; teruskan ke `client.CreateContainer(...)`.
6. `web/src/views/ContainersView.vue`: `form.docker_volumes` + field textarea di tab Docker (placeholder `/home/origrata/data:/data:ro (satu per baris; host & container path absolut)`); note: "Rootfs container bersifat sementara — data persisten hanya lewat bind mount di atas."; payload `docker_volumes: form.docker_volumes.trim() || undefined`; reset sukses; detail: `n-descriptions-item label="Volume"` (v-if runtime docker) → `selected.docker_volumes || '-'`.

## Pengujian

- **dockdrv** (`docker_test.go`, RED dulu): `TestParseVolumes` — kasus: `"/a:/b"` valid; `"/a:/b:ro"` → `"/a:/b:ro"`; `"/a:/b:rw"` → `"/a:/b"`; `"/a:/b:RO"` → `"/a:/b:ro"` (case-insensitive); path relatif `"a:/b"` error; `"a:b:c:d"` error (kolon); mode `"x"` error; baris kosong di-skip; `""` → nil tanpa error. `TestCreateContainerBody` diperluas: binds terisi → body HostConfig memuat `Binds` persis; binds kosong → key `Binds` absen (regresi body lama).
- **db** (`internal/db/container_test.go` baru): `TestCreateContainerDockerVolumesRoundtrip` — sqlite temp (pola vm_test.go): CreateContainer dengan DockerVolumes → Create → Get/List → field kembali utuh; container tanpa volume → `''`.
- **API**: validasi terikat unit ParseVolumes + wiring dibaca reviewer (pola preseden networks-page Review Focus 3).
- **Web**: `cd web && npm run build` exit 0.
- **Live (host dev kini punya daemon 29.1.3!)**: checklist owner — buat container docker dengan bind `/tmp/opencode/bindtest:/data:ro` (isi folder host dulu) → task sukses → running → `docker exec` (terminal owner, grup docker) membuktikannya read-only + isinya ada; panel detail menampilkan volume.

## Risiko

- `:` dalam path host tidak didukung (batas sintaks Docker) — error jujur di validasi; biaya: kasus exotic harus pakai path tanpa kolon.
- Signature CreateContainer berubah — compiler memaksa semua pemanggil; risiko nol lolos (build gagal bila ada yang terlewat).
- Migrasi ADD COLUMN pada DB existing: modernc sqlite mendukung ALTER ADD COLUMN — pola identik 0023 yang sudah terbukti.
