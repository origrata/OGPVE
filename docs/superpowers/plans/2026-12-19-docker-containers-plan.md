# Docker Containers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Pengguna dapat membuat dan menjalankan container Docker dari panel Containers OGPVE, berdampingan dengan container LXC existing, lewat Docker Engine API di node.

**Architecture:** Kolom runtime baru pada tabel `containers`; paket `internal/dockdrv` (HTTP stdlib di atas unix socket) untuk pull/create/lifecycle/inspect/logs/exec-attach; `ContainerManager` bercabang per runtime di handler `ct.*` existing; API memvalidasi payload docker dan menolak snapshot/clone untuk docker; UI mendapat pemilih runtime + field docker.

**Tech Stack:** Go (`internal/db`, `internal/dockdrv` baru, `internal/hypervisor`, `internal/api`, `internal/nodeinfo`), Vue 3 + Naive UI (web/), Docker Engine API.

**Spec:** docs/superpowers/specs/2026-12-19-docker-containers-design.md

## Global Constraints

- Runtime default `lxc`; baris lama tidak berubah perilaku (kolom baru ber-default aman).
- Input pengguna tidak pernah menjadi shell host: semua operasi lewat JSON API daemon; nama container deterministik `ogpve-<ctid>`.
- Docker tidak terdeteksi di node → pilihan runtime Docker nonaktif di UI dengan hint; API tetap menolak create docker bila task gagal — pesan error jujur.
- Snapshot/clone untuk runtime docker ditolak 400 di API (dan error di handler bila terlanjur terantre).
- Commit per task gaya repo; verifikasi sebelum klaim selesai.

## Review Focus

1. **Socket Docker = root**: pastikan tidak ada jalur input→shell host (semua JSON terstruktur, cmd sebagai array). Pin: unit dockdrv memeriksa body request create persis (Task 2) + inspeksi handler (Task 4).
2. **Pull gagal di tengah stream**: task error terbaca, baris container tidak menggantung di status `creating` selamanya (ikuti pola kegagalan create LXC). Pin handler test Task 4.
3. **Container dihapus manual di luar OGPVE** (`docker rm`): inspect 404 dipetakan ke `stopped`, destroy tetap sukses (idempoten). Pin fake-daemon test Task 2/4.
4. **Snapshot/clone pada docker** harus 400 di API. Pin HTTP test Task 5.
5. **Console exec pada image tanpa `/bin/sh`**: pesan jelas ke WS dan koneksi ditutup, bukan hang. Pin unit Task 3.

---
<!-- Task 1 — skema DB -->

### Task 1: Kolom runtime docker pada tabel containers

**Files:**
- Create: `internal/db/migrations/0023_docker_runtime.sql`
- Modify: `internal/db/container.go` (struct `Container`, `containerColumns`, scan, insert)
- Modify: `internal/db/ct_snapshot.go` (insert clone menyertakan kolom baru)
- Test: `internal/api/containers_test.go` atau test db existing (round-trip)

**Interfaces:**
- Consumes: sistem migrasi bernomor existing.
- Produces: field `Container.Runtime`, `Container.RuntimeID`, `Container.DockerImage`, `Container.DockerCommand`, `Container.DockerEnv`, `Container.DockerPorts`, `Container.DockerRestart` (JSON tags gaya existing, `omitempty`); migrasi:
  ```sql
  ALTER TABLE containers ADD COLUMN runtime TEXT NOT NULL DEFAULT 'lxc' CHECK (runtime IN ('lxc','docker'));
  ALTER TABLE containers ADD COLUMN runtime_id TEXT NOT NULL DEFAULT '';
  ALTER TABLE containers ADD COLUMN docker_image TEXT NOT NULL DEFAULT '';
  ALTER TABLE containers ADD COLUMN docker_command TEXT NOT NULL DEFAULT '';
  ALTER TABLE containers ADD COLUMN docker_env TEXT NOT NULL DEFAULT '';
  ALTER TABLE containers ADD COLUMN docker_ports TEXT NOT NULL DEFAULT '';
  ALTER TABLE containers ADD COLUMN docker_restart TEXT NOT NULL DEFAULT 'no' CHECK (docker_restart IN ('no','always','unless-stopped','on-failure'));
  ```
- Method baru: `SetContainerRuntimeID(ctx, ctid, runtimeID string) error` (pola `SetContainerStatus` existing).

- [ ] **Step 1: Temukan semua situs SQL containers**

Run: `grep -rn "FROM containers\|INTO containers\|UPDATE containers" internal/db/*.go`
Expected: situs insert (create + clone di ct_snapshot.go), select via `containerColumns`, update status/node — semua diperbarui menyertakan kolom baru (clone docker tidak akan dipakai, tetapi insert-nya tetap harus valid).

- [ ] **Step 2: Migrasi + struct + query**

Buat file migrasi di atas; tambah field struct; perbarui `containerColumns` dan `scanContainer` (urutan kolom = urutan scan); insert create/clone menyertakan kolom baru dari nilai struct; tambah `SetContainerRuntimeID`.

- [ ] **Step 3: Test round-trip**

Di test db/api existing untuk containers tambah: buat container dengan `Runtime:"docker", DockerImage:"busybox:latest"` → baca ulang → field sama; buat tanpa field baru → `Runtime=="lxc"`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/db/ ./internal/api/ -v`
Expected: PASS semua (regresi LXC existing).

- [ ] **Step 5: Commit**

```bash
git add internal/db/migrations/0023_docker_runtime.sql internal/db/container.go internal/db/ct_snapshot.go
git commit -m "feat: kolom runtime docker pada tabel containers"
```

---
<!-- Task 2 — dockdrv client -->

### Task 2: Paket `internal/dockdrv` — klien Docker Engine API

**Files:**
- Create: `internal/dockdrv/docker.go`
- Test: `internal/dockdrv/docker_test.go` (fake daemon: `httptest.Server` + klien yang baseURL-nya diarahkan ke server itu — konstruktor klien menerima `httpClient`/`baseURL` untuk test, pola `runQemuImg`/fake existing di repo)

**Interfaces:**
- Produces:
  - `type Client struct{…}`; `NewClient(socketPath string) *Client` (kosong → env `OGPVE_DOCKER_SOCKET` → `/var/run/docker.sock`; transport dial unix, `Proxy: nil`).
  - `NewClientWithHTTP(baseURL string, hc *http.Client) *Client` (untuk test).
  - `Available(ctx) (bool, string, error)` — `GET /_ping` (200 → true) + `GET /version` (field `Version`).
  - `PullImage(ctx, ref string, onLine func(string)) error` — `POST /images/create?fromImage=<name>&tag=<tag>`; ref tanpa tag → `latest`; digest `@sha256:` didukung sebagai fromImage penuh tanpa tag; stream JSON per baris `{status, progressDetail:{current,total}, error}` → `onLine` untuk baris status (gabung current/total bila ada); `error` field → error jaringan digabung; HTTP non-2xx → error memuat body.
  - `type PortBinding struct{ HostPort, ContainerPort int; Proto string }`
  - `CreateContainer(ctx, name, image string, cmd, env []string, ports []PortBinding, memoryMB int64, nanoCPUs int64, restart string) (string, error)` — body JSON persis: `Image`, `Cmd` (hanya bila non-kosong), `Env`, `ExposedPorts` dari ports, `HostConfig{PortBindings, Memory: memMB<<20 (0 bila 0), NanoCPUs, RestartPolicy{Name: restart}}`; respons `{"Id": …}`.
  - `Start(ctx, id)`, `Stop(ctx, id)` (query `t=10`), `Pause(ctx, id)`, `Unpause(ctx, id)`, `Remove(ctx, id, force bool)` — DELETE `?force=true&v=false`.
  - `InspectState(ctx, idOrName string) (string, error)` — `GET /containers/{id}/json` → `State.Status` dipetakan: `running→running`, `paused→frozen`, `created/restarting/exited/dead/removing→stopped`; **404 → `"stopped"`** (dihapus di luar OGPVE, Review Focus #3).
  - `Logs(ctx, id string, tail int) (string, error)` — `GET /containers/{id}/logs?stdout=1&stderr=1&tail=N`; demux frame stdcopy (8-byte header: stream byte + big-endian length) menjadi teks polos.

- [ ] **Step 1: Write the failing tests (fake daemon)**

`httptest` server merekam request (method/path/query/body) dan menjawab fixture:
- `TestAvailable`: /_ping 200 + /version `{"Version":"27.0.0"}` → (true, "27.0.0", nil); server mati (URL tak terjangkau) → (false, "", _).
- `TestPullImage`: stream 3 baris JSON status ("Pulling fs layer", progressDetail, "Status: Downloaded") → onLine menerima 3 baris (baris progres memuat angka); baris `{"errorDetail":{"message":"manifest unknown"},"error":"manifest unknown"}` → error memuat pesan.
- `TestCreateContainerBody`: tangkap body → assert `Image`, `Cmd` sebagai array, `Env`, `ExposedPorts` kunci `8080/tcp`, `HostConfig.PortBindings["8080/tcp"][0].HostPort=="8080"`, `Memory==512<<20`, `NanoCPUs`, `RestartPolicy.Name=="unless-stopped"`.
- `TestInspectStateMapping`: fixture status paused → `frozen`; 404 → `stopped` tanpa error.
- `TestLogsDemux`: body framed dua frame (stdout+stderr) → teks gabungan tanpa header biner.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/dockdrv/ -v`
Expected: FAIL (build error: paket belum ada)

- [ ] **Step 3: Implement `docker.go`**

Semua operasi di atas dengan HTTP client dari konstruktor. Error HTTP non-2xx: `fmt.Errorf("docker <op>: HTTP %d: <body>")` (body dibatasi 512 byte). Konteks diteruskan ke semua request.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/dockdrv/ -v`
Expected: PASS semua.

- [ ] **Step 5: Commit**

```bash
git add internal/dockdrv/docker.go internal/dockdrv/docker_test.go
git commit -m "feat: klien Docker Engine API (dockdrv) di atas unix socket"
```

---
<!-- Task 3 — exec attach -->

### Task 3: `ExecAttach` + cabang console agent untuk docker

**Files:**
- Modify: `internal/dockdrv/docker.go` (`ExecAttach`)
- Modify: `cmd/ogpve-agent/containerconsole.go` (cabang runtime docker)
- Test: `internal/dockdrv/docker_test.go` (hijack fixture)

**Interfaces:**
- Consumes: pola hijack HTTP existing repo bila ada (builder cari: `grep -rn Hijack internal/ cmd/` — bila tidak ada, implementasi dari nol mengikuti dokumentasi Docker exec hijack).
- Produces: `Client.ExecAttach(ctx, containerID string, cmd []string) (net.Conn, error)` — `POST /containers/{id}/exec` body `{AttachStdin:true, AttachStdout:true, AttachStderr:true, Tty:true, Cmd}` → `POST /exec/{id}/start {Detach:false, Tty:true}` dengan hijack koneksi; respons hijacked dibaca header HTTP sampai `\r\n\r\n` lalu stream mentah (TTY) dikembalikan sebagai `net.Conn` (implementasi `hijackedConn` membungkus sisa buffer awal). Gagal exec-start (mis. exit 126/no shell) → error dengan body awal bila ada.

- [ ] **Step 1: Write the failing test**

Fake server dengan `http.Hijacker`: balas create-exec `{"Id":"exec1"}`, pada start lakukan hijack, tulis `HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\n\r\n` lalu `hello-from-container` lalu tutup. Test: `ExecAttach` → baca → teks sama; jalur error: balas 404 pada create-exec → error.

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/dockdrv/ -run TestExecAttach -v`
Expected: FAIL (build error)

- [ ] **Step 3: Implement ExecAttach + cabang console**

- `ExecAttach` sesuai Interfaces (perhatikan: request start harus tanpa `ContentLength` HTTP biasa — gunakan `http.NewRequest` + `req.Header.Set("Connection","Upgrade")`, `Upgrade: tcp`, lalu dari respons `resp.Body` yang sudah ter-hijack oleh Transport (`httputil.DumpResponse` tidak dipakai); pendekatan lazim: gunakan `client.Do` dan ambil `resp.Body.(io.ReadWriteCloser)` bila tersedia — untuk transport unix kustom, implementasikan dial hijack manual bila itu yang bekerja di test; **call builder: pilih mekanisme yang lolos test hijack fixture, catat di ledger**).
- `containerconsole.go`: muat detail container; bila `Runtime=="docker"`: client dockdrv dari socket env/default; `ExecAttach(ctx, runtimeID-or-name, []string{"/bin/sh"})`; gagal → tulis pesan `Gagal membuka shell di container: <err>` ke WS lalu tutup; sukses → jembatan dua arah pola existing (WS↔conn). Cabang LXC tidak berubah.

- [ ] **Step 4: Run tests + build**

Run: `go test ./internal/dockdrv/ ./cmd/... -v`
Expected: PASS; `go build ./...` bersih.

- [ ] **Step 5: Commit**

```bash
git add internal/dockdrv/docker.go internal/dockdrv/docker_test.go cmd/ogpve-agent/containerconsole.go
git commit -m "feat: docker exec-attach untuk console container Docker"
```

---
<!-- Task 4 — dispatch ContainerManager -->

### Task 4: Dispatch runtime di ContainerManager (create/lifecycle/destroy/state)

**Files:**
- Modify: `internal/hypervisor/containers.go` (cabang per runtime di `handleCreate`, `lifecycle`, handler start, `handleDestroy`, pembacaan state)
- Modify: `internal/hypervisor/manager.go` (field klien docker + injeksi untuk test)
- Test: `internal/hypervisor/containers_test.go` (atau file baru mengikuti pola fake existing)

**Interfaces:**
- Consumes: `dockdrv.Client` (Task 2/3) via field `Manager.dockerClient func() *dockdrv.Client` (default `dockdrv.NewClient("")`, bisa di-override test dengan server fake); field DB Task 1; pola worker+fake dari `TestLiveSnapshotViaFakeQMPAndQGA`.
- Produces: perilaku per spec — create docker: pull (log progres via `tc.Log`, throttle: hanya baris status berubah) → create `ogpve-<ctid>` → `SetContainerRuntimeID` → start → status `running`; gagal pull/create → task error dan status baris kembali mengikuti pola kegagalan create LXC existing (builder mengikuti jalur error `handleCreate` LXC apa adanya); lifecycle docker via API; freeze→pause; destroy → Remove(force) lalu hapus baris; clone/snapshot docker → error `tidak didukung untuk runtime docker`.

- [ ] **Step 1: Write the failing handler tests**

Fake daemon HTTP (server test Task 2 dipakai ulang sebisa mungkin; pola injeksi field): worker nyata + Manager.
- Create sukses: terekam pull (query fromImage benar), create (name `ogpve-<ctid>`), start; baris `runtime_id` terisi; status DB `running`.
- Pull error (stream errorDetail) → task `error`, tidak ada create yang terpanggil, status baris mengikuti pola gagal-create existing (assert persis pola itu).
- Stop lalu start docker → panggilan stop/start benar; destroy → DELETE force terpanggil dan baris hilang.
- Clone/snapshot create pada runtime docker → task error pesan tidak didukung.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/hypervisor/ -run 'TestDocker' -v`
Expected: FAIL (dispatch belum ada — create docker berjalan ke jalur LXC / error)

- [ ] **Step 3: Implement dispatch**

Di setiap handler `ct.*` yang relevan: tepat setelah memuat detail container, `if detail.Runtime == "docker" { return cm.dockerX(tc, detail) }` dengan fungsi docker terpisah di file baru `internal/hypervisor/docker_containers.go` (pisahkan dari jalur LXC agar regresi nol). Parsing konfigurasi docker dari kolom: command = JSON array (string kosong → nil), env = baris `KEY=VALUE` (baris tanpa `=` dilewati), ports = parse `host:container[/proto]` (tak valid → error task jelas), memori/cores → `Memory`/`NanoCPUs = cores*1e9` (0 bila tak diset). Nama daemon: `ogpve-<ctid>`.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/hypervisor/ -v`
Expected: PASS semua (termasuk snapshot/clone LXC existing — regresi nol).

- [ ] **Step 5: Commit**

```bash
git add internal/hypervisor/docker_containers.go internal/hypervisor/containers.go internal/hypervisor/containers_test.go internal/hypervisor/manager.go
git commit -m "feat: dispatch runtime docker di ContainerManager"
```

---
<!-- Task 5 — API -->

### Task 5: API create docker + endpoint logs + penolakan snapshot/clone docker

**Files:**
- Modify: `internal/api/containers.go`
- Modify: `internal/api/api.go` (route logs)
- Modify: `web/src/api/client.ts` (TIPE payload container docker + `containerLogs`) — bagian UI lengkap di Task 6
- Test: `internal/api/containers_test.go`

**Interfaces:**
- Consumes: field DB Task 1; `dockdrv` tidak dipakai API secara langsung untuk logs — **call builder: logs dibaca API langsung ke daemon bila socket terjangkau dari proses API (topologi sekarang satu host), atau lewat agent bila pola existing mengharuskannya; pilih mengikuti cara console proxy bekerja (agent) bila API--agent terpisah, dan catat di ledger.** Bila lewat agent: tambah endpoint agent `GET /v1/containers/{ctid}/logs` dan API memproksikan (pola `handleContainerConsole`).
- Produces: `POST /containers` menerima `runtime:"docker"` + `docker_image`, `docker_command` (array), `docker_env`, `docker_ports`, `docker_restart`; validasi: image wajib & pola aman, ports bentuk valid, env baris `KEY=VALUE`, restart dalam enum → 400 bila tidak; `GET /containers/{ctid}/logs?tail=` (default 200, maks 5000) → `{logs}` untuk docker, 400 untuk LXC; snapshot create/clone pada docker → 400 `runtime docker tidak mendukung snapshot/clone` (sebelum antrean).

- [ ] **Step 1: Write the failing HTTP tests**

- Create docker tanpa image → 400; ports `"abc"` → 400; env baris tanpa `=` → 400; restart `"terbang"` → 400.
- Create docker valid → 201, detail `runtime=="docker"`, image tersimpan (task tidak dieksekusi di test ini — worker tidak jalan; baris saja).
- Snapshot create pada container docker → 400; clone docker → 400.
- Logs pada container LXC → 400.
- Regresi: create LXC existing tetap 201 default `runtime:"lxc"`.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/api/ -run 'TestContainer' -v`
Expected: FAIL (validasi/field belum ada)

- [ ] **Step 3: Implement**

- Input struct create container diperluas field docker opsional; validasi per Interfaces di `validateContainerCreate` existing (atau fungsi baru di containers.go mengikuti pola file).
- Route `GET /api/v1/containers/{ctid}/logs` privilege `PrivVMAudit`; handler memuat container (404 pola existing), runtime != docker → 400, muat logs via jalur terpilih (call builder di Interfaces), balas `{logs}`.
- Di handler snapshot/clone container existing: setelah memuat container, docker → 400 sebelum enqueue.

- [ ] **Step 4: Run tests**

Run: `go test ./internal/api/ -v`
Expected: PASS semua.

- [ ] **Step 5: Commit**

```bash
git add internal/api/containers.go internal/api/api.go internal/api/containers_test.go web/src/api/client.ts
git commit -m "feat: API container docker + endpoint logs + tolak snapshot/clone docker"
```

---
<!-- Task 6 — nodeinfo + UI -->

### Task 6: Deteksi Docker di node-info + UI runtime Docker

**Files:**
- Modify: `internal/nodeinfo/*.go` (`docker_available`, `docker_version`)
- Test: `internal/nodeinfo/*_test.go` (bila ada pola fake existing)
- Modify: `web/src/views/ContainersView.vue`

**Interfaces:**
- Consumes: `dockdrv.NewClient("").Available` (Task 2); tipe client Task 5.
- Produces: node-info JSON memuat `docker_available` bool + `docker_version` string; UI: kolom badge runtime; form buat dengan pemilih runtime (Docker disabled + hint bila `docker_available` false dari node terpilih); bagian Docker (image, command, env, ports, restart policy); memori/cores dipakai bersama; tombol snapshot/clone disembunyikan untuk docker; panel detail punya area "Log" (muat 200 baris + tombol muat ulang) untuk docker.

- [ ] **Step 1: Implement nodeinfo**

Di `Collect`: panggil `dockdrv.NewClient("").Available(ctx)` dengan timeout singkat (2 dtk); isi field; gagal → `false` + `""` (tidak pernah menggagalkan collect).

- [ ] **Step 2: Implement UI**

Ikuti pola form/panel existing persis (label bahasa Indonesia gaya repo): pemilih runtime di atas form buat; seksi bersyarat per runtime; submit payload sesuai runtime; badge `Docker`/`LXC` di tabel (kolom baru "Runtime"); panel detail: sembunyikan snapshot/clone bila docker; area Log dengan `<pre>` + tombol "Muat ulang log" (hanya docker).

- [ ] **Step 3: Typecheck + build**

Run: `cd web && npm run build`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add internal/nodeinfo/ web/src/views/ContainersView.vue web/src/api/client.ts
git commit -m "feat: UI container Docker + deteksi daemon di node-info"
```

---
<!-- Task 7 — live E2E -->

### Task 7: Verifikasi live — buat container busybox via UI dengan Docker nyata

**Files:**
- Test: `/tmp/opencode/ogpve-shots/docker_e2e_test.py` (throwaway)

**Interfaces:**
- Consumes: seluruh Task 1–6; Docker Engine di host uji (langkah 1).

- [ ] **Step 1: Siapkan Docker Engine di host uji**

Run: `which dockerd || (sudo apt-get update && sudo apt-get install -y docker.io)` lalu `sudo dockerd` (background, data-root default) dan `docker version` untuk membuktikan daemon jalan. Bila daemon tidak bisa jalan di lingkungan ini (mis. overlay tak tersedia), catat buktinya di log sesi, turunkan E2E ke: fake-daemon integration test yang sudah ada + screenshot UI dengan opsi Docker nonaktif — dan nyatakan keterbatasan itu di ledger; jangan klaim live bila tidak.

- [ ] **Step 2: Tulis skrip uji**

Playwright/API: login → `/containers` → Buat: runtime Docker, image `busybox:latest`, command `sleep infinity` (JSON array di payload UI), env `UJI=ok`, port `18080:80` opsional hanya bila image melayani (busybox httpd tidak otomatis — lewati port, cukup env) → submit → tunggu task create sukses via API poll → assert detail: runtime docker, status running → `docker exec` di host membuktikan env (`docker exec ogpve-<ctid> printenv UJI` → `ok`) → console UI: buka console container, ketik `echo halo` (bila busybox sh tersedia) → screenshot → stop via UI → start via UI → destroy → assert `docker ps -a` bersih dari nama ogpve itu.

- [ ] **Step 3: Jalankan**

Run: `/tmp/opencode/pw-venv/bin/python /tmp/opencode/ogpve-shots/docker_e2e_test.py`
Expected: `ALL OK` (atau keterbatasan Step 1 tercatat jujur di ledger).

- [ ] **Step 4: Catat hasil di ledger; tidak ada commit kode dari task ini.**

---