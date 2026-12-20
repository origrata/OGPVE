# Volume/Bind Mount Container Docker Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Container Docker mendapat konfigurasi storage persisten via bind mount (`docker_volumes`) ujung-ke-ujung: migrasi → DB → parser driver → HostConfig.Binds → validasi API → wiring agent → UI create+detail.

**Architecture:** Mengikuti pola persis field docker existing (teks baris mentah di DB/API; `dockdrv.ParseVolumes` satu-satunya parser; validasi API memanggil parser yang sama; handler agent parse sebelum `CreateContainer`; UI textarea pola env/ports). Signature `CreateContainer` bertambah parameter `binds []string` di akhir — compiler memaksa semua pemanggil ikut.

**Tech Stack:** Go 1.27.5 (modernc sqlite, fake-daemon test dockdrv), Vue 3 + Naive UI (verifikasi vue-tsc/vite).

**Spec:** docs/superpowers/specs/2026-12-20-docker-container-volumes-design.md

## Global Constraints

- Scope HANYA bind mount; named volumes + kuota disk per-container = non-goal (backlog/limitasi native docker.io ext4 — stated di spec).
- Sintaks bind: `host:container[:ro|rw]`; path HARUS absolut; `:` dalam path = error jujur ("path tidak boleh mengandung ':'"); mode lain dari ro/rw = error; `rw` dinormalkan ke bentuk 2-bagian; baris kosong di-skip; string kosong → `nil, nil`.
- Create-only (tidak ada edit container existing); jalur LXC (`storage_id`) tidak tersentuh.
- Migrasi gaya 0023: satu `ALTER TABLE containers ADD COLUMN docker_volumes TEXT NOT NULL DEFAULT '';` file `0024_docker_volumes.sql`.
- `containerColumns`/INSERT/scanContainer: `docker_volumes` di posisi AKHIR semua (pola positional Scan).
- Verifikasi: `go test ./...` + gofmt/vet bersih; `cd web && npm run build` exit 0.
- **Restart instance dev WAJIB `sg docker -c "/home/origrata/OGPVE/scripts/run-dev.sh restart"`** — sesi executor tidak bergrup docker; restart biasa membuat agent kehilangan akses socket (regresi docker_available).
- Commit gaya repo (prefix `feat:` + deskripsi Indonesia).

## Review Focus

1. **Body create docker TIDAK berubah untuk container tanpa volume** (regresi jalur existing): binds kosong → key `Binds` absen dari HostConfig. Pin: perluasan `TestCreateContainerBody` (dua arah: dengan & tanpa binds).
2. **Path relatif / kolon dalam path / mode aneh ditolak di API SEBELUM task enqueue** — error jelas, bukan kegagalan daemon nanti. Pin: `TestParseVolumes` (semua kasus tolak) + wiring `validateDockerCreate` dibaca reviewer.
3. **Migrasi aman untuk DB existing** (container lama → `''`, tidak ada dampak). Pin: `TestCreateContainerDockerVolumesRoundtrip` (Open pada DB baru menjalankan seluruh migrasi berurutan) + review SQL.
4. **Agent gagal JELAS bila parse volumes gagal** (task error dengan pesan parser, bukan crash/silent). Pin: wiring `docker_containers.go` dibaca reviewer (pola `fail()` existing) — unit parse menutup semantik.
5. **Detail UI menampilkan volume & rootfs-sementara jujur** — Pin: checklist visual owner (tanpa runner frontend).

---

### Task 1: Backend — migrasi + DB + dockdrv + API + wiring agent

**Files:**
- Create: `internal/db/migrations/0024_docker_volumes.sql`, `internal/db/container_test.go`, (test) `TestParseVolumes` di `internal/dockdrv/docker_test.go`
- Modify: `internal/db/container.go`, `internal/dockdrv/docker.go`, `internal/dockdrv/docker_test.go`, `internal/api/containers.go`, `internal/hypervisor/docker_containers.go`

**Interfaces:**
- Consumes: pola `ParsePorts` (docker.go:494-522), `validateDockerCreate` (containers.go:396-427), handler create agent (docker_containers.go:86), pola sqlite temp test (vm_test.go), fake daemon dockdrv (`startFakeDocker`/`fakeDocker`).
- Produces: `dockdrv.ParseVolumes(s string) ([]string, error)`; `dockdrv.Client.CreateContainer(ctx, name, image string, cmd, env []string, ports []PortBinding, memoryMB int64, nanoCPUs int64, restart string, binds []string) (string, error)`; `db.Container.DockerVolumes string` + `db.NewContainer.DockerVolumes string` (json `docker_volumes,omitempty`); kolom DB `containers.docker_volumes`. Task 2 consumes: field `docker_volumes` pada payload create + response container (json).

- [ ] **Step 1: RED — tulis test yang gagal**

a) `internal/dockdrv/docker_test.go`:
- `TestParseVolumes` — tabel kasus (input → expect): `"/a:/b"` → `["/a:/b"]`; `"/a:/b:ro"` → `["/a:/b:ro"]`; `"/a:/b:rw"` → `["/a:/b"]`; `"/a:/b:RO"` → `["/a:/b:ro"]`; `"a:/b"` → error; `"/a:b:c:d"` → error; `"/a:/b:x"` → error; `"  \n/a:/b\n"` → `["/a:/b"]` (skip baris kosong); `""` → nil, nil.
- `TestCreateContainerBody` DILUASKAN: panggil dengan binds `[]string{"/h:/c:ro"}` → body create (tangkap via fakeDocker) memuat `HostConfig.Binds == ["/h:/c:ro"]`; dan pemanggilan binds `nil` → key `Binds` ABSEN (assert body tanpa "Binds").

b) `internal/db/container_test.go` (baru):
- `TestCreateContainerDockerVolumesRoundtrip` — `Open(filepath.Join(t.TempDir(),"ct.db"))` (menjalankan semua migrasi); `CreateContainer(ctx, NewContainer{Name:"ct-vol", Cores:1, MemoryMB:512, Runtime:"docker", DockerImage:"busybox:latest", DockerVolumes:"/a:/b:ro"})` → container hasil: `DockerVolumes == "/a:/b:ro"`; container lain tanpa volume → `''`.

Run: `go test ./internal/dockdrv/ ./internal/db/ -run 'Volumes|CreateContainerBody' -v`
Expected: GAGAL compile — `ParseVolumes`/field `DockerVolumes` undefined + signature CreateContainer belum cocok (RED Go).

- [ ] **Step 2: Implementasi**

1. `internal/db/migrations/0024_docker_volumes.sql`: `ALTER TABLE containers ADD COLUMN docker_volumes TEXT NOT NULL DEFAULT '';`
2. `internal/db/container.go`: struct `Container` + `NewContainer`: field `DockerVolumes string \`json:"docker_volumes,omitempty"\`` sesudah DockerRestart; `containerColumns` += `, docker_volumes`; INSERT: kolom + `?` + argumen `in.DockerVolumes`; `scanContainer`: `&c.DockerVolumes` di akhir.
3. `internal/dockdrv/docker.go`: `ParseVolumes` (mirip ParsePorts): split "\n" → trim → skip kosong → `parts := strings.Split(line, ":")` → `len(parts) == 2 || len(parts) == 3` (selainnya: `fmt.Errorf("format volume harus host:container[:ro]: %s", line)` — pesan menyebut batasan kolon bila >3); host=parts[0], cont=parts[1] — keduanya harus `strings.HasPrefix(..., "/")` (else `fmt.Errorf("path host/container harus absolut: %s", line)`); bila 3 bagian: `strings.ToLower(parts[2])` == "ro" → out += host+":"+cont+":ro"; == "rw" → out += host+":"+cont; else error `fmt.Errorf("mode volume harus ro|rw: %s", line)`.
4. `CreateContainer`: parameter `binds []string` di akhir; setelah blok restart-policy: `if len(binds) > 0 { hc["Binds"] = binds }`. Update SEMUA pemanggil: `internal/hypervisor/docker_containers.go:86` (+ parse: `binds, err := dockdrv.ParseVolumes(c.DockerVolumes)` sebelum panggilan; `err != nil` → `return fail(fmt.Errorf("volume docker: %w", err))`) dan test dockdrv yang memanggil CreateContainer.
5. `internal/api/containers.go` `validateDockerCreate`: setelah blok ParsePorts → `if _, err := dockdrv.ParseVolumes(in.DockerVolumes); err != nil { return err }`.

- [ ] **Step 3: GREEN + suite + gofmt/vet**

Run: `go test ./internal/dockdrv/ ./internal/db/ -run 'Volumes|CreateContainerBody' -v && gofmt -l cmd internal && go vet ./... && go test ./...`
Expected: semua PASS; gofmt kosong; suite hijau.

- [ ] **Step 4: Commit**

```bash
git add internal/db/migrations/0024_docker_volumes.sql internal/db/container.go internal/db/container_test.go internal/dockdrv/docker.go internal/dockdrv/docker_test.go internal/api/containers.go internal/hypervisor/docker_containers.go
git commit -m "feat: container docker — bind mount volume (docker_volumes) ujung-ke-ujung"
```

---

### Task 2: UI — field Volume di modal Buat Container + tampilan detail

**Files:**
- Modify: `web/src/views/ContainersView.vue`

**Interfaces:**
- Consumes: payload create `docker_volumes?: string` (Task 1 Produces, json `docker_volumes,omitempty`); response container `docker_volumes`.
- Produces: tidak ada downstream.

- [ ] **Step 1: Implementasi UI**

1. `form` reactive: `docker_volumes: ''` (sesudah docker_restart).
2. Tab Docker modal: field textarea (pola Env/Ports):
   `<n-form-item label="Volume (bind mount)" class="span-2"><n-input v-model:value="form.docker_volumes" type="textarea" :rows="2" placeholder="/home/origrata/data:/data:ro (satu per baris; path host & container absolut)" style="width: 100%" /></n-form-item>`
   + note `n-text depth="3"`: "Rootfs container bersifat sementara (hilang saat destroy) — data persisten hanya lewat bind mount di atas."
   (Sesuaikan struktur grid/field dengan tab Docker existing — field spans penuh seperti Command/Ports.)
3. `createContainer()` payload cabang docker: `docker_volumes: form.docker_volumes.trim() || undefined`.
4. Reset pasca-sukses: `form.docker_volumes = ''` (ikut blok reset yang ada).
5. Panel detail (kartu `CT <ctid>`): `<n-descriptions-item v-if="selected.runtime === 'docker'" label="Volume">{{ selected.docker_volumes || '-' }}</n-descriptions-item>`.

- [ ] **Step 2: Verifikasi build**

Run: `cd web && npm run build`
Expected: vue-tsc bersih + `✓ built` exit 0.

- [ ] **Step 3: Restart instance (WAJIB sg docker) + smoke**

Run: `make build-go && sg docker -c "/home/origrata/OGPVE/scripts/run-dev.sh restart"`
Expected: health OK; `curl :8081/v1/node/info` masih `docker_available: True` (grup docker TERPELEHARA — jangan restart tanpa sg).

- [ ] **Step 4: Checklist visual + live owner**

1. Modal Buat Container → runtime Docker → field "Volume (bind mount)" + note rootfs sementara.
2. Buat `mkdir -p /tmp/opencode/bindtest && echo isi > /tmp/opencode/bindtest/halo.txt` lalu create container `ct-bind-1` image `busybox:latest` command `["sleep","infinity"]` volume `/tmp/opencode/bindtest:/data:ro` → task sukses → status running.
3. Detail panel: baris Volume menampilkan `/tmp/opencode/bindtest:/data:ro`.
4. Bukti isi (terminal owner, grup docker): `docker exec <name> cat /data/halo.txt` → tercetak; `docker exec <name> sh -c 'touch /data/x'` → DITOLAK (read-only).
5. Container tanpa volume → body create tak berubah (task sukses seperti sebelumnya).

- [ ] **Step 5: Commit**

```bash
git add web/src/views/ContainersView.vue
git commit -m "feat: UI — field volume bind mount + tampilan di detail container docker"
```
