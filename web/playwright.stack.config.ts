import { defineConfig } from '@playwright/test'

// End-to-end tests against the real thing: the Vite dev server, the Go backend, and Authentik with its login
// page. Needs the dev stack: `task dev:up`. Run with `task e2e:stack`.
//
// With FRK_E2E_ORIGIN set, nothing is started and the tests run against that server instead: one that has the web
// app built into it (the same binary the container image holds), so the production page policy and static serving
// are what the browser meets. `task e2e:embedded` does that.
const origin = process.env.FRK_E2E_ORIGIN

export default defineConfig({
  testDir: 'e2e/stack',
  fullyParallel: false, // the tests share one Authentik, and sign people in and out
  workers: 1,
  timeout: 60_000,
  use: { baseURL: origin ?? 'http://localhost:5173', viewport: { width: 1440, height: 900 } },
  webServer: origin
    ? undefined
    : [
        { command: 'pnpm exec vite --port 5173 --strictPort --bypass-lock', url: 'http://localhost:5173', reuseExistingServer: true },
        {
          command: "sh -c '. deploy/dev/env.sh && go run ./cmd/frk serve'",
          cwd: '..',
          url: 'http://localhost:8080/healthz',
          reuseExistingServer: true,
          timeout: 120_000,
        },
      ],
})
