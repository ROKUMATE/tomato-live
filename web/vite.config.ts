import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

const api = process.env['BASE_URL'] ?? 'http://localhost:8080'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    // The content policy forbids inline scripts, and data: only for images.
    modulePreload: { polyfill: false },
    assetsInlineLimit: 0,
    // Their licences ask for it. Served at /licenses.md.
    license: { fileName: 'licenses.md' },
    chunkSizeWarningLimit: 1200, // MapLibre, which is loaded after the text
  },
  // `make web-dev`: the pages from here, the rest from a running server.
  server: { proxy: { '/api': api, '/docs': api } },
  test: { environment: 'jsdom', include: ['src/**/*.test.{ts,tsx}'] },
})
