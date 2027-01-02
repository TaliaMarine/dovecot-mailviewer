import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'
import vuetify from 'vite-plugin-vuetify'
import { pdfHost } from './vite-plugins/pdfHost.ts'

export default defineConfig({
  plugins: [vue(), vuetify({ autoImport: true }), pdfHost(fileURLToPath(new URL('.', import.meta.url)).replace(/\/$/, ''))],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: {
    port: 5173,
    // The app is reached at this origin in development, so the browser sends its cookies and Origin here.
    proxy: { '/api': 'http://localhost:8080', '/auth': 'http://localhost:8080' },
  },
  test: { environment: 'jsdom', include: ['src/**/*.test.ts'], server: { deps: { inline: ['vuetify'] } } },
})
