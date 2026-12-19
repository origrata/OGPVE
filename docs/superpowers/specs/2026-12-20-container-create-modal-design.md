# Desain: Buat Container — modal bertab mengikuti pola Buat VM

**Tanggal:** 2026-12-20 · **Status:** Disetujui (owner, 2026-12-20 — "jalankan")
**Lingkup:** `web/src/views/ContainersView.vue` saja. Nol perubahan backend/API.

## Intent & mengapa

Form "Buat Container" kini kartu `n-form inline` yang selalu menempel di atas halaman
(`ContainersView.vue:353-396`): field berjejal satu baris, berganti mengikuti runtime,
tanpa struktur — tidak konsisten dengan alur "Buat VM" yang sudah matang
(`VMsView.vue`: toolbar → `n-modal preset="card"` → `n-tabs` → validasi menyebut nama
tab → reset pasca-sukses). Tujuan: satu UX pembuatan yang konsisten di seluruh panel.

## Goals / non-goals

- **Goal:** create-container menjadi modal bertab persis pola Buat VM; validasi & reset
  mengikuti pola yang sama; gating Docker (`dockerAvailable`) tetap.
- **Non-goal:** mengubah `createContainer()` (logika API), halaman/flow lain, fitur edit
  container, komponen/library baru (semua dari Naive UI + pola Swal yang sudah ada).

## Konstraksi

- Satu file: `web/src/views/ContainersView.vue` (template + penambahan kecil script + CSS lokal).
- Verifikasi build: `cd web && npm run build` (vue-tsc typecheck + vite build) — command
  uji yang dipakai milestone docker-containers (Task 6).
- Verifikasi visual oleh owner di browser (sesi login aktif di host ini).

## Pendekatan

1. **Dipilih — 2 tab dinamis:** `Umum` (Nama, Runtime, CPU, RAM) + tab runtime aktif
   (`LXC` atau `Docker`, hanya satu yang dirender); ganti Runtime di Umum → auto-lompat ke
   tab runtime-nya. Bersih, tidak memamerkan field tak relevan.
2. Ditolak — 3 tab statis (Umum/LXC/Docker selalu tampil): field runtime tak aktif tetap
   terlihat → membingungkan.
3. Ditolak — kartu inline dipertahankan/dipindah: tidak memenuhi permintaan "modal, tab
   seperti Buat VM".

## Desain yang disetujui (detail)

- **Toolbar** replacing kartu inline, meniru `VMsView` `.page-toolbar`: catatan
  "N container terdaftar" + tombol `Muat ulang` (loading=`loading`) + `Buat Container`
  (primary, ikon plus) → buka modal.
- **Modal:** `n-modal preset="card" title="Buat Container"`, lebar
  `min(720px, calc(100vw - 2rem))`, `:mask-closable="!creating"` `:closable="!creating"`.
- **Form:** `n-form label-placement="top"` + `n-tabs type="line" animated`; grid 2 kolom
  lokal `ct-form-grid` (mirip `vm-form-grid`, Nama `span-2`, media 560px → 1 kolom).
- **Tab Umum:** Nama, Runtime (opsi + gating docker tersedia), CPU (core, 1–64), RAM (MB).
- **Tab LXC** (runtime=lxc): Distro, Rilis, Storage rootfs, Bridge, Unprivileged + catatan
  existing (unduh template images.linuxcontainers.org; unprivileged default aman ADR-0001).
- **Tab Docker** (runtime=docker): Image, Command, Restart, Env, Ports + catatan existing
  (pull otomatis; bridge default Docker + port publishing).
- **Footer:** Batal (`:disabled="creating"`) + Buat (primary, `:loading="creating"`,
  `:disabled` sama dengan sekarang: nama kosong ATAU docker tanpa image).
- **Validasi** pola VM (Swal tema gelap `swalDark` bila pola itu diimpor; else `dialog`
  naive — keputusan implementer, pesan wajib menyebut tab): docker tanpa image →
  "Isi image pada tab Docker."
- **Pasca-sukses:** modal tertutup, form reset (nama + field runtime), pesan task existing
  ("Pembuatan container diantrekan …") tidak berubah.
- `watch(form.runtime)` → `activeTab` lompat ke tab runtime (umpan balik visual).

## Tersisa untuk implementer

- Nama ref (`showCreateModal`, `creating`, `activeTab`), impor Swal vs dialog naive,
  detail CSS — semua mekanis, tidak mengubah apa pun di atas.
