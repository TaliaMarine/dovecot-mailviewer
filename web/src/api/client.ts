import createClient, { type Middleware } from 'openapi-fetch'
import type { paths } from './schema'

// The CSRF token comes from GET /api/v1/me and is bound to the session (02 §1). Every state-changing request
// carries it in a header. The browser adds the Origin header by itself.
let csrfToken = ''
let onUnauthorized: () => void = () => {}

export function setCsrfToken(token: string): void {
  csrfToken = token
}

/** Called when any request other than /me answers 401: the session ended while the page was open. */
export function setUnauthorizedHandler(fn: () => void): void {
  onUnauthorized = fn
}

const SAFE_METHODS = new Set(['GET', 'HEAD', 'OPTIONS'])

export const csrfAndSession: Middleware = {
  onRequest({ request }) {
    if (!SAFE_METHODS.has(request.method) && csrfToken) request.headers.set('X-CSRF-Token', csrfToken)
    return request
  },
  onResponse({ request, response }) {
    if (response.status === 401 && !new URL(request.url).pathname.endsWith('/me')) onUnauthorized()
    return response
  },
}

/** A client against the API. `fetch` is injectable for tests. */
export function createApi(fetchImpl?: typeof fetch) {
  const c = createClient<paths>({
    baseUrl: new URL('/api/v1', globalThis.location?.origin ?? 'http://localhost').toString().replace(/\/$/, ''),
    credentials: 'same-origin',
    // Resolved at call time, not captured at import, so a test (or a polyfill) can replace global fetch.
    fetch: fetchImpl ?? ((input: Request) => globalThis.fetch(input)),
  })
  c.use(csrfAndSession)
  return c
}

export const api = createApi()
