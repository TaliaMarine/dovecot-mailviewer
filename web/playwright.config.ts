import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: 'e2e',
  testIgnore: 'stack/**', // those need the whole dev stack: see playwright.stack.config.ts
  fullyParallel: true,
  use: { baseURL: 'http://localhost:4173', viewport: { width: 1440, height: 900 } },
  webServer: { command: 'VITE_DEMO=1 pnpm exec vite --port 4173 --strictPort --bypass-lock', url: 'http://localhost:4173', reuseExistingServer: true },
})
