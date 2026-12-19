# Desain: Container Docker di OGPVE (runtime berdampingan dengan LXC)

**Tanggal:** 2026-12-19
**Status:** pendekatan disetujui pemilik repo (opsi A — Docker Engine API driver, cakupan v1 terbatas)

## Intent & Why

OGPVE hari ini menjalankan container hanya lewat LXC (rootfs distro). Banyak beban kerja sudah berbentuk image Docker (`nginx`, `postgres`, `busybox` untuk uji) dan operator mengharapkan membuat container dari image langsung dari panel yang sama, tanpa VM. Fitur ini menambah runtime Docker sebagai pilihan di samping LXC, dengan semua mesin existing (antrean task, status, console, RBAC container) dipakai ulang.

## Goals

- Buat container Docker dari image (pull otomatis saat create bila belum ada), dengan command override, env vars, port publishing `host:container[/proto]`, limit memori/CPU dari field existing, dan restart policy.
- Lifecycle penuh lewat task yang sama: start, stop/shutdown, freeze/unfreeze (pause/unpause Docker), destroy; status diselaraskan dari daemon (`inspect`).
- Console exec (attach TTY) lewat jalur console existing; endpoint log (tail) untuk observasi.
- Deteksi ketersediaan Docker per node: bila daemon tidak terjangkau, pilihan runtime Docker dinonaktifkan di UI dengan penjelasan.

## Non-goals

- Manajemen image penuh (list/tag/push/prune), volume & network kustom, compose file, swarm.
- Snapshot/clone untuk runtime Docker (ditolak eksplisit di API, tombol disembunyikan di UI).
- Registry ber-auth (pull hanya image publik tanpa kredensial di v1).
- Podman (API kompatibelnya bisa menyusul dengan driver yang sama).

## Anti-goals

- Socket Docker adalah setara root di host: fitur tidak boleh memperluas permukaan ini ke pengguna tanpa privilege container existing, dan tidak boleh meneruskan input shell dari UI ke host (semua interaksi lewat JSON API daemon).
- Mengganti atau mengganggu jalur LXC yang sudah berjalan.

## Constraints (temuan recon 2026-12-19)

- Subsistem container existing: tabel `containers` (kolom distro/release/arch/unprivileged khas LXC), tasks `ct.*` di `ContainerManager` (agent), driver `lxcdrv` shell-out ke `lxc-*`, console WS via lxc-attach, snapshot/clone LXC. Route & privilege container sudah ada (`PrivVMAllocate`, `PrivVMPowerMgmt`, `PrivVMDelete`, `PrivVMConsole`, `PrivVMSnapshot*`, `PrivVMClone`).
- Host pengembangan tidak memiliki Docker/Podman terpasang (tidak ada biner/socket) — daemon adalah prasyarat node yang harus dideteksi agent, bukan dipasang otomatis oleh OGPVE.
- `internal/api/containers.go` membuat baris DB sebelum task `ct.create` berjalan; status awal `creating`.
- Node info dikumpulkan `internal/nodeinfo` dan ditampilkan UI (pola deteksi existing seperti mode root LXC di `lxcdrv`).

## Approaches

1. **Driver Docker Engine API berdampingan (dipilih).** Paket baru `internal/dockdrv` (HTTP stdlib di atas unix socket, tanpa dependensi baru) + kolom runtime pada `containers`; dispatch di `ContainerManager` berdasarkan runtime. Memakai ulang antrean task, status, console, RBAC.
2. **Podman API.** Serupa secara teknis (endpoint kompatibel Docker), rootless dimungkinkan — tetapi yang diminta Docker secara eksplisit dan host target adalah node Ubuntu dengan Docker Engine. Ditolak untuk v1; bentuk driver dibuat cukup tipis untuk menambahkannya nanti.
3. **Runtime tertanam (containerd/runc client di agent).** Tanpa prasyarat daemon, tetapi dependensi dan kompleksitas storage/network driver sangat besar untuk nilai yang sama. Ditolak.

## Keputusan how (call saya, atas persetujuan pendekatan A)

- **Skema (migrasi 0023):** tambah kolom ke `containers`:
  - `runtime TEXT NOT NULL DEFAULT 'lxc' CHECK (runtime IN ('lxc','docker'))`
  - `runtime_id TEXT NOT NULL DEFAULT ''` (ID container Docker; kosong untuk LXC)
  - `docker_image TEXT NOT NULL DEFAULT ''`, `docker_command TEXT NOT NULL DEFAULT ''` (JSON array string), `docker_env TEXT NOT NULL DEFAULT ''` (baris `KEY=VALUE`), `docker_ports TEXT NOT NULL DEFAULT ''` (baris `host:container[/tcp|udp]`), `docker_restart TEXT NOT NULL DEFAULT 'no'` CHECK IN ('no','always','unless-stopped','on-failure')
  - Baris lama otomatis `lxc` (default), nol perubahan perilaku.
- **Driver `internal/dockdrv`:** klien HTTP di atas unix socket (`/var/run/docker.sock`, override env `OGPVE_DOCKER_SOCKET`):
  - `Available(ctx) (bool, version string)` — `GET /_ping` + `GET /version`.
  - `PullImage(ctx, ref, onProgress func(line string)) error` — `POST /images/create?fromImage=&tag=` (ref dipecah nama:tag; digest didukung apa adanya), stream JSON status diteruskan sebagai log task (throttle baris duplikat).
  - `CreateContainer(ctx, name, image, cmd []string, env []string, ports []PortBinding, memMB, nanoCPUs, restart) (id string, err error)` — `HostConfig.PortBindings`, `Resources.Memory/NanoCPUs`, `RestartPolicy`; `POST /containers/create?name=ogpve-<ctid>`.
  - `Start/Stop/Pause/Unpause/Remove` — endpoint lifecycle standar (stop timeout 10 dtk).
  - `InspectState(ctx, idOrName) (status string, err error)` — map `running→running`, `paused→frozen`, `created/exited/dead→stopped` (created saat baru dibuat sebelum start ditangani alur create).
  - `ExecAttach(ctx, id, cmd)` — `POST /containers/{id}/exec` (Tty) lalu `POST /exec/{id}/start` hijack; mengembalikan `net.Conn` stream mentah untuk jembatan WS.
  - `Logs(ctx, id, tail) (string, error)` — `GET /containers/{id}/logs?stdout=1&stderr=1&tail=N`, demux stdcopy bila bukan TTY stream (log API selalu framed).
- **Dispatch di agent:** `ContainerManager` bercabang pada `detail.Runtime` di setiap handler `ct.*`:
  - `ct.create` (docker): pull (log progres) → create (simpan `runtime_id` via update baris) → start → status `running`.
  - `ct.start|stop|shutdown`: API Docker; `ct.freeze|unfreeze` → pause/unpause.
  - `ct.destroy`: `Remove(force)` lalu baris DB dihapus pola existing.
  - `ct.clone|ct.snapshot.*` (docker): error jelas `tidak didukung untuk runtime docker` (API juga menolak lebih awal).
  - Sinkronisasi status existing membaca `State()` driver — untuk docker dari `InspectState`.
- **API:** `POST /containers` menerima `runtime` (`lxc` default | `docker`); validasi docker: `image` wajib non-kosong dan cocok pola referensi aman (huruf/angka/`._-/:@`), ports parse bentuk `host:container[/tcp|udp]` angka valid, env baris `KEY=VALUE`, command sebagai array string JSON pada payload (bukan string shell). `GET /containers/{ctid}/logs?tail=` (default 200, maks 5000) — privilege `PrivVMAudit`, hanya runtime docker (LXC → 400).
  Snapshot/clone pada container docker → 400 dengan pesan jelas (sebelum antrean).
- **Node info:** `Collect` menambah `docker_available` (bool) + `docker_version` (string, kosong bila tidak ada).
- **Console agent:** `containerconsole.go` bercabang: docker → `ExecAttach` dengan `/bin/sh` (fallback: image tanpa shell → pesan jelas di layar console dari handler: tulis teks `image tidak memiliki shell` lalu tutup? — call builder: exec `/bin/sh -c`? Menjalankan `sh` langsung; bila exec gagal start, kirim pesan error ke WS dan tutup).
- **UI ContainersView:**
  - Kolom runtime badge (`LXC`/`Docker`) pada tabel.
  - Form buat: pemilih runtime; bagian LXC existing vs bagian Docker (image, command, env textarea, ports textarea, restart policy select). Pilihan Docker `disabled` + hint bila node-info `docker_available==false`; memori/cores dipakai sebagai limit untuk kedua runtime.
  - Panel detail: tombol snapshot/clone disembunyikan untuk docker; tombol Console tetap; tab/area "Log" mendaftar 200 baris terakhir (tombol muat ulang).
- **Keamanan:** semua operasi lewat JSON API daemon; socket hanya diakses proses agent; tidak ada shell host yang terbentuk dari input pengguna (nama container deterministik `ogpve-<ctid>`).

## Verifikasi

- **Unit `dockdrv` (fake daemon):** server HTTP unix-socket palsu (pola fake QMP existing: listener unix + handler pencatat) — pull stream mengurai status, create meneruskan PortBindings/Resources/RestartPolicy benar, lifecycle memanggil path yang benar, inspect memetakan status, logs mendemux stdcopy.
- **Handler:** create docker sukses (pull→create→start, `runtime_id` tersimpan, status running), pull gagal → task error dan baris tidak menggantung di `creating` selamanya (ikuti pola kegagalan create LXC existing), destroy memanggil remove force.
- **HTTP:** create docker tanpa image → 400; ports tak valid → 400; snapshot pada docker → 400; logs pada LXC → 400; create LXC existing tetap hijau (regresi).
- **Live E2E:** pasang Docker Engine di host uji (apt docker.io; jalankan dockerd; bila lingkungan tak mendukung daemon, E2E dibatasi sampai bukti ketidakmampuan tercatat dan verifikasi mengandalkan fake-daemon + satu pull nyata via CLI docker untuk membuktikan jalur), buat container `busybox` via UI (runtime Docker, command `sleep infinity` via entrypoint override atau image `hello-world` untuk create+start+logs), assert status running + exec echo via console/QGA setara (docker exec lewat API), destroy, assert daftar bersih. Screenshot form + detail.
- Typecheck/build frontend per task (pola repo).

## Left to builder

- Nama persis field JSON payload (mengikuti gaya existing di `containers.go`).
- Sumber resolusi socket (env `OGPVE_DOCKER_SOCKET` vs flag agent) — pilih satu, catat di ledger.
- Perilaku kegagalan pull sebagian (stream error di tengah) mengikuti pola log task existing.
- Urutan commit: migrasi+skema → dockdrv+fake test → dispatch handler → API+validasi → console attach → nodeinfo → UI → E2E.

## Size

Proyek penuh: spec ini + rencana ~7 task. Permukaan terbesar: klien daemon + hijack console; sisanya pola existing.