import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vitest/config'
import { searchForWorkspaceRoot } from 'vite'
import vue from '@vitejs/plugin-vue'
import vuetify from 'vite-plugin-vuetify'
import { pdfHost } from './vite-plugins/pdfHost.ts'

export default defineConfig({
  plugins: [vue(), vuetify({ autoImport: true }), pdfHost(fileURLToPath(new URL('.', import.meta.url)).replace(/\/$/, ''))],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: {
    port: 5173,
    // The help pages are the Markdown files of docs/help, which sit beside web/ (so that GitHub shows the same text). The dev server
    // may serve them; the production build reads them from disk, and deploy/Dockerfile copies them next to web/.
    fs: { allow: [searchForWorkspaceRoot(process.cwd()), fileURLToPath(new URL('../docs/help', import.meta.url))] },
    // The app is reached at this origin in development, so the browser sends its cookies and Origin here.
    proxy: { '/api': 'http://localhost:8080', '/auth': 'http://localhost:8080' },
  },
  test: { environment: 'jsdom', include: ['src/**/*.test.ts'], server: { deps: { inline: ['vuetify'] } } },
})
