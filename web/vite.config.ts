/// <reference types="vitest/config" />
import { readFileSync } from 'node:fs'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// The API compares the browser's Origin with the request Host, so the proxy
// keeps the dev server's Host header: never set changeOrigin here
// (docs/ui-development.md).
const api = process.env.BOOELUO_API ?? 'http://127.0.0.1:55760'

export default defineConfig({
  plugins: [
    react(),
    {
      name: 'project-license',
      apply: 'build',
      generateBundle() {
        this.emitFile({ type: 'asset', fileName: 'LICENSE.txt', source: readFileSync(new URL('../LICENSE', import.meta.url)) })
      },
    },
  ],
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: { '/v1': { target: api } },
  },
  preview: {
    host: '127.0.0.1',
    port: 4173,
    strictPort: true,
    proxy: { '/v1': { target: api } },
  },
  build: {
    // The API serves the build under a strict CSP (no inline script/style).
    license: { fileName: 'THIRD_PARTY_LICENSES.txt' },
    assetsInlineLimit: 0,
    sourcemap: false,
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.{ts,tsx}'],
  },
})
