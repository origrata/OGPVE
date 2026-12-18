# OGPVE Design System — MASTER (dark ops console)

Global Source of Truth untuk seluruh panel OGPVE. Implementasi token ada di
`web/src/style.css` (CSS vars + kelas bersama) dan `web/src/theme.ts`
(overrides Naive UI di atas `darkTheme`). Halaman baru: baca MASTER ini;
override per-halaman (bila ada) living di `pages/<name>.md`.

> Asal keputusan: hasil pencarian skill `ui-ux-pro-max` —
> `--design-system "ops monitoring console data-dense dashboard"` (Dark Mode
> OLED + palet "Operational green + incident red + maintenance amber"),
> style `data-dense-dashboard`, color match "Coding Bootcamp — terminal dark
> + success green", guidance chart "Real-Time Streaming" (grid gelap, history
> memudar, jangan sandarkan arti pada warna saja).
>
> Adaptasi sadar: font rekomendasi Fira Code/Fira Sans tidak dipakai karena
> proyek sudah self-host **Plus Jakarta Sans + JetBrains Mono** (@fontsource,
> tanpa dependensi baru) — mood "technical, precise" tetap terpenuhi.
> Stack `vue` di database skill tidak memiliki entri (0 hasil), jadi pedoman
> implementasi memakai default Naive UI + panduan umum.
>
> Revisi de-slop (frontend-design skill): palet hasil pencarian awal
> (near-black + acid green, label ALL-CAPS mono, meta-string titik-tengah,
> gradient login, kartu KPI identik) adalah tell generik AI. Diubah menjadi:
> base harbor-blue yang sengaja terlihat biru, aksen brand teal telemetri
> khusus interaksi (hijau hanya status OK), label sentence-case sans (mono
> hanya data sungguhan), login rata tanpa dekorasi, KPI satu strip divider.

## 1. Prinsip

1. **Console, bukan landing page.** Kepadatan data > dekorasi. Nilai besar
   mono, label kecil uppercase, bar progres semantik.
2. **Warna = status operasional.** Hijau = aman/running, amber =
   maintenance/paused/waspada, merah = insiden/error/kritis, sky = info.
   Jangan pernah memakai warna sebagai satu-satunya pembawa arti — selalu
   ada teks/ikon/label (grade A11y chart streaming).
3. **Kontras 4.5:1 minimum.** Teks di atas aksen teal memakai **ink gelap**
   `#042F2E` (bukan putih — putih di `#2DD4BF` hanya ~1.9:1). Teks status di
   atas surface gelap memakai varian terang (`--color-success-text` dsb.).
4. **Gerak bermakna & singkat.** Transisi 150ms; grafik real-time tanpa
   animasi per-update (`animation: false` di ECharts, polling 5 dtk);
   hormati `prefers-reduced-motion` (sudah di `style.css`).
5. **Sentuh ≥ 44px** untuk target di layar sentuh (nav item 44px di mobile;
   desktop 38px dapat diterima karena pointer presisi).

## 2. Token warna (`:root` di style.css)

### Surface (slate dark)

| Token | Nilai | Pemakaian |
|---|---|---|
| `--color-background` | `#0C1526` | dasar halaman/konten (harbor blue) |
| `--color-surface` | `#111E36` | kartu, panel, modal |
| `--color-surface-hover` | `#1A2A47` | hover surface |
| `--color-surface-sunken` | `#0A1220` | blok terminal/log/kode |
| `--color-foreground` | `#F8FAFC` | teks utama/headline |
| `--color-foreground-secondary` | `#CBD5E1` | teks isi |
| `--color-muted-foreground` | `#94A3B8` | label, caption, placeholder |
| `--color-border` | `#223453` | border kartu |
| `--color-border-strong` | `#2E4A75` | border input/tabel, scrollbar |
| `--color-border-subtle` | `rgba(148,163,184,.12)` | divider halus |

Sidebar shell: `#0A1220` (lebih gelap dari konten) + border kanan
`rgba(148,163,184,.10)`. Topbar sticky: `rgba(12,21,38,.85)` + blur 12px.

### Brand (white-label hooks)

`--brand-accent: #2DD4BF` (teal telemetri, khusus interaksi),
`--brand-accent-hover: #5EEAD4`, `--brand-accent-ink: #042F2E`,
`--brand-ring: #2DD4BF`, shadow rgba teal. Hijau `#22C55E` BUKAN brand —
ia murni status OK/running di tabel status semantik bawah.
Branding store runtime boleh menimpa `--brand-*` di `documentElement`;
fallback `var(--brand-x, default)` tidak boleh dipakai untuk shadow dengan
alpha berbeda per-role (pelajaran lama: satu `--brand-accent-soft` tidak bisa
menggantikan 0.20/0.25/0.15 sekaligus — definisikan per-role).

### Status semantik

| Peran | Base | Teks (di atas gelap) | Soft bg | Border |
|---|---|---|---|---|
| success/running | `#22C55E` | `#4ADE80` | `rgba(34,197,94,.12)` | `rgba(34,197,94,.3)` |
| warning/paused | `#F59E0B` | `#FBBF24` | `rgba(245,158,11,.12)` | `rgba(245,158,11,.3)` |
| danger/error | `#EF4444` | `#F87171` | `rgba(239,68,68,.12)` | `rgba(239,68,68,.3)` |
| destructive (fill tombol) | `#DC2626` | teks putih | — | — |
| info | `#38BDF8` | `#7DD3FC` | `rgba(56,189,248,.12)` | `rgba(56,189,248,.3)` |

Ambang operasional untuk bar/pill resource: **<70 aman · 70–89 waspada ·
≥90 kritis** (helper `level()` di DashboardView).

## 3. Tipografi

- UI: `--font-sans` = Plus Jakarta Sans Variable (self-host).
- Data/ID/log/hostname/kron: `--font-mono` = JetBrains Mono Variable.
  Gunakan mono untuk: VMID, task id, timestamp, perintah, IP, cron, angka
  KPI besar.
- Skala: xs 12 · sm 13 · base 14 · lg 16 · xl 20 · 2xl 24 · 3xl 30 px.
  Base 14px = dense console. Line-height 1.55. Judul `letter-spacing:-.015em`.
- Label section/nav-group: sentence case, sans 12–13px semibold, warna
  `#8CA0C2`/muted — **tanpa** uppercase tracked-out dan **tanpa** mono.
  Mono hanya untuk data sungguhan (angka, hostname, IP, ID, perintah, cron),
  bukan untuk label dekoratif. Meta-string titik-tengah ("a · b · c") dan
  label "KATA — fragmen" dilarang; tulis kalimat biasa.
- Mobile ≤768px: root font-size dinaikkan agar input ≥16px (cegah zoom iOS).

## 4. Spacing, radius, shadow

- Spacing: xs 2 · sm 6 · md 10 · lg 16 · xl 20 · 2xl 28 · 3xl 40 px.
  Grid kartu: gap 14px; padding kartu 16–28px (`card-pad` 28px).
- Radius: sm 6 · md 8 · lg 12 (kartu) · xl 16 (modal). Pill = 999px.
- Shadow gelap rendah: sm `0 1px 2px rgba(0,0,0,.4)` · md `0 4px 14px
  rgba(0,0,0,.45)` · lg `0 14px 36px rgba(0,0,0,.55)`. Tidak ada glow.

## 5. Komponen

### Shell (AppLayout.vue)

- Sidebar 248px, brand mark (node-in-host: rect luar stroke aksen + fill
  dalam) + wordmark "OGPVE" + sub "control plane" mono uppercase.
- Nav dikelompokkan (Infrastruktur / Operasi / Administrasi) dengan label
  group sentence-case sans. Item: ikon SVG 17px + label 13px; **aktif** =
  bg `rgba(45,212,191,.10)`, teks `#5EEAD4`, indikator bar 3px kiri.
- Item "segera" = disabled + chip "segera" (jangan hapus; roadmap terlihat).
- User block bawah sidebar: avatar inisial (soft green), username, role mono.
- Mobile ≤900px: sidebar jadi drawer (translateX) + scrim + burger di topbar;
  item nav min 44px.

### Ikon

`web/src/components/AppIcon.vue` — SVG inline gaya Lucide, stroke
currentColor 1.8, `aria-hidden`. **Dilarang emoji sebagai ikon.** Tambah ikon
baru = tambah entri markup di `icons` + union `IconName`.

### Tombol

- Primary: fill `--color-accent` + ink `--color-accent-ink` (≥4.5:1).
- Ghost/default: surface + border strong.
- Danger: fill `#DC2626` + putih (4.8:1). Warning: fill amber + ink `#451A03`.
- Naive Button: lihat `theme.ts` (textColorPrimary dsb. sudah di-ink-kan).

### Kartu & tabel

- `.card` = surface + border + radius-lg + shadow-sm; `.card-pad` padding 28.
- KPI ringkasan = **satu strip** (`kpi-strip` di DashboardView): sel-sel
  dipisah divider vertikal, bukan kartu-kartu identik yang terpisah. Di
  mobile ≤900px jadi grid 2 kolom, ≤540px satu kolom ber-divider horizontal.
- Tabel padat: full-bleed di dalam kartu (`:content-style="{padding:0}"`),
  `size="small"`, header `rgba(148,163,184,.05)` + teks muted 600, hover baris
  `rgba(148,163,184,.06)`, border baris `rgba(148,163,184,.10)`.
- Kolom aksi: tombol `size="tiny"`; aksi destruktif selalu `type="error"` +
  dialog konfirmasi.

### Tag status (NTag)

running/success → `success`; paused/warning → `warning`; stopped/default →
`default`; transisi/unknown → `info`; template → `warning`. Warna tag
di-override per-type di `theme.ts` (soft bg + teks terang + border 30%).

### Form

- Label selalu terlihat (tidak placeholder-only); error dekat field/atap form
  (`n-alert type=error`), sukses via message.
- Input: bg sunken `#0B1120`, border `#2C3A55`, focus ring hijau
  `boxShadowFocus rgba(34,197,94,.2)`.

### Blok terminal (log task, perintah QEMU)

`.task-log` / `.qemu-cmd`: bg `--color-surface-sunken`, border subtle,
mono 12px, line-height 1.6, `pre-wrap`. Log task: follow-bottom saat task
berjalan (watch + nextTick).

## 6. Grafik (ECharts, VMsView)

- `backgroundColor: 'transparent'`, `animation: false` (polling 5 dtk).
- Series: CPU/utama `#22C55E` (+area gradient memudar ke 0), disk baca
  `#38BDF8`, tulis `#F59E0B`, memori `#A78BFA`. `showSymbol:false`,
  width 1.5–2.
- Axis label `#64748B` 10px, axisLine `#334155`, splitLine
  `rgba(148,163,184,.08)`. Tooltip `#1E293B`/border `#334155`/teks `#E2E8F0`.
- Legend hanya bila >1 series; ikon roundRect 12×3.
- Jangan sandarkan arti pada warna saja: beri nama series + legenda/label.

## 7. Aksesibilitas (wajib)

- Kontras teks ≥4.5:1 (palet di atas sudah dihitung).
- `:focus-visible` outline 2px aksen (global, jangan dihapus).
- Nav item = `router-link` (bisa keyboard, `aria-current="page"` saat aktif).
- Item disabled: `aria-disabled`, bukan sekadar opacity.
- Bar resource: `role="img"` + `aria-label` persentase.
- `prefers-reduced-motion` dimatikan global (style.css) — jangan tambah
  animasi baru tanpa cek.
- Ikon dekoratif `aria-hidden="true"`; tombol ikon wajib `aria-label`.

## 8. Anti-pattern (jangan)

- Emoji sebagai ikon; glow/neon berlebihan; gradien dekoratif di surface.
- Label ALL-CAPS tracked-out / eyebrow mono; meta-string titik-tengah;
  kartu-kartu identik tanpa hierarki (pakai strip + divider untuk KPI).
- Near-black samar + satu aksen acid sebagai identitas (tell generik):
  base harus ter-commit pada hue-nya (harbor blue), aksen brand terpisah
  dari warna status.
- Putih di atas aksen terang (`#2DD4BF`/`#22C55E`) untuk teks — pakai ink gelap.
- Animasi grafik per-update data; transisi >300ms.
- Placeholder sebagai satu-satunya label.
- Hover-only untuk aksi penting (touch).
- Tabel lebar tanpa overflow handling di mobile.
- Hardcode hex di view — pakai token CSS/Naive theme.

## 9. Checklist pra-rilis (UI panel)

- [ ] Semua teks ≥4.5:1 di surface-nya (cek palet tabel §2).
- [ ] Ikon SVG (AppIcon), bukan emoji; tombol ikon ada aria-label.
- [ ] Focus terlihat; navigasi keyboard utuh; reduced-motion dihormati.
- [ ] Status selalu punya teks/ikon, bukan warna saja.
- [ ] Hover/active/loaded/disabled feedback ada di semua kontrol.
- [ ] Mobile 375px: tanpa scroll horizontal; target sentuh ≥44px.
- [ ] Token dari style.css/theme.ts; tidak ada hex liar di view.
- [ ] `npm run typecheck && npm run build` lolos.