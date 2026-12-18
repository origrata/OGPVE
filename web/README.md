# web/ — Frontend Vue 3 OGPVE (M2)

Stack: Vue 3 + Vite + TypeScript + Pinia + Vue Router + Naive UI (tema gelap).

Tema & desain: dark ops console — token CSS + kelas bersama di `src/style.css`,
overrides Naive UI di `src/theme.ts`, ikon SVG inline di `src/components/AppIcon.vue`,
shell di `src/layouts/AppLayout.vue`. Keputusan desain terdokumentasi di
`../design-system/ogpve/MASTER.md` (baca sebelum menambah halaman/komponen baru).
Hasil `npm run build` ditulis ke `../internal/webui/dist` dan ter-embed ke binary
`ogpve-api` — satu berkas untuk deploy. Artefak build diabaikan git (selain `.gitkeep`).

```bash
npm install$   # sekali (atau npm ci bila package-lock.json ada)
npm run dev    # Vite 5173 + proxy /api ke API dev 127.0.0.1:8080 (HMR)
npm run build  # typecheck + build ke internal/webui/dist
```

Dari root repo, `make build` menjalankan build-ui lalu build-go (urutan penting:
binary meng-embed hasil UI). `make run-api` melakukan hal yang sama.
