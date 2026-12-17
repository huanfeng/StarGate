/// <reference types="vitest/config" />
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { fileURLToPath } from 'node:url'

const target = process.env.VITE_API_TARGET || 'http://127.0.0.1:8080'
const browsers = ['chrome87', 'edge88', 'firefox78', 'safari14']

export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: { target: browsers, cssTarget: browsers, outDir: '../internal/httpapi/static', emptyOutDir: true },
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: {
    host: process.env.VITE_DEV_HOST || '0.0.0.0',
    port: Number(process.env.VITE_DEV_PORT || '5174'),
    proxy: { '/api': { target, changeOrigin: true } },
  },
  test: { environment: 'jsdom', setupFiles: ['./vitest.setup.ts'], globals: true },
})
