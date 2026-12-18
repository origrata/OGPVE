import { fileURLToPath } from 'node:url'
import path from 'node:path'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

const here = path.dirname(fileURLToPath(import.meta.url))

// Hasil build ditulis ke internal/webui/dist agar ter-embed ke binary ogpve-api.
export default defineConfig({
  plugins: [vue()],
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:8080',
      '/health': 'http://127.0.0.1:8080',
      '/ready': 'http://127.0.0.1:8080',
    },
  },
  // noVNC 1.7 memakai top-level await; pre-bundle dev harus pakai target
  // esnext (build.target di bawah hanya mengatur produksi).
  optimizeDeps: {
    esbuildOptions: {
      target: 'esnext',
    },
  },
  build: {
    // noVNC 1.7 memakai top-level await (butuh target es2022+)
    target: 'es2022',
    outDir: path.resolve(here, '../internal/webui/dist'),
    emptyOutDir: false,
  },
})
