import { describe, expect, it, vi } from 'vitest'
import { createApi, setCsrfToken, setUnauthorizedHandler } from './client'

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function recorder(status = 200, body: unknown = { ok: true }) {
  const seen: Request[] = []
  const f = vi.fn(async (r: Request) => {
    seen.push(r.clone())
    return json(body, status)
  })
  return { f: f as unknown as typeof fetch, seen }
}

describe('API client', () => {
  it('sends the CSRF token on state-changing requests only', async () => {
    setCsrfToken('tok-123')
    const { f, seen } = recorder()
    const api = createApi(f)
    await api.GET('/meta')
    await api.POST('/echo' as never, {} as never)
    expect(seen[0]!.headers.get('X-CSRF-Token')).toBeNull()
    expect(seen[1]!.headers.get('X-CSRF-Token')).toBe('tok-123')
    expect(seen[1]!.method).toBe('POST')
  })

  it('sends no token header before there is a session', async () => {
    setCsrfToken('')
    const { f, seen } = recorder()
    await createApi(f).POST('/echo' as never, {} as never)
    expect(seen[0]!.headers.has('X-CSRF-Token')).toBe(false)
  })

  it('reports a 401 on any call except /me', async () => {
    const handler = vi.fn()
    setUnauthorizedHandler(handler)
    const { f } = recorder(401, { title: 'Unauthorized' })
    const api = createApi(f)
    await api.GET('/me')
    expect(handler).not.toHaveBeenCalled() // /me answering 401 is the normal "not signed in" answer
    await api.GET('/meta')
    expect(handler).toHaveBeenCalledOnce()
    setUnauthorizedHandler(() => {})
  })

  it('does not report other errors as a lost session', async () => {
    const handler = vi.fn()
    setUnauthorizedHandler(handler)
    for (const status of [403, 404, 429, 500]) {
      await createApi(recorder(status).f).GET('/meta')
    }
    expect(handler).not.toHaveBeenCalled()
    setUnauthorizedHandler(() => {})
  })

  it('uses the page origin and same-origin credentials', async () => {
    const { f, seen } = recorder()
    await createApi(f).GET('/meta')
    expect(new URL(seen[0]!.url).pathname).toBe('/api/v1/meta')
    expect(seen[0]!.credentials).toBe('same-origin')
  })
})
