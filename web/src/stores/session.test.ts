import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useSessionStore } from './session'

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const ME = {
  id: 'usr_1', name: 'Alice Example', email: 'alice@franking.test', role: 'user', mailbox_connected: false,
  csrf_token: 'csrf-abc', session_expires_at: '2030-01-01T00:00:00Z', features: { ai: false, mcp: false },
}

let assign: ReturnType<typeof vi.fn>
let calls: { url: string; method: string; headers: Headers }[]

function stubServer(handler: (url: URL, req: Request) => Response | Promise<Response>) {
  calls = []
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), 'http://localhost'), init)
    calls.push({ url: req.url, method: req.method, headers: req.headers })
    return handler(new URL(req.url), req)
  })
}

beforeEach(() => {
  setActivePinia(createPinia())
  assign = vi.fn()
  vi.stubGlobal('location', { assign, pathname: '/m/inbox', search: '?q=1', origin: 'http://localhost' })
})

describe('session store', () => {
  it('is signed in when /me answers, and keeps the CSRF token for later requests', async () => {
    stubServer(() => json(ME))
    const s = useSessionStore()
    await s.load()
    expect(s.status).toBe('signed-in')
    expect(s.me?.name).toBe('Alice Example')
    expect(s.isAdmin).toBe(false)
  })

  it('knows admins', async () => {
    stubServer(() => json({ ...ME, role: 'admin' }))
    const s = useSessionStore()
    await s.load()
    expect(s.isAdmin).toBe(true)
  })

  it('is anonymous on 401, not an error', async () => {
    stubServer(() => json({ title: 'Unauthorized' }, 401))
    const s = useSessionStore()
    await s.load()
    expect(s.status).toBe('anonymous')
    expect(s.me).toBeNull()
  })

  it('says unreachable when the server cannot be reached or answers nonsense', async () => {
    vi.stubGlobal('fetch', async () => {
      throw new TypeError('network down')
    })
    const s = useSessionStore()
    await s.load()
    expect(s.status).toBe('unreachable')

    stubServer(() => new Response('<html>bad gateway</html>', { status: 502 }))
    await s.load(true)
    expect(s.status).toBe('unreachable')
  })

  it('asks once when many navigations ask at the same time', async () => {
    stubServer(() => json(ME))
    const s = useSessionStore()
    await Promise.all([s.load(), s.load(), s.load()])
    await s.load()
    expect(calls.filter((c) => c.url.endsWith('/api/v1/me'))).toHaveLength(1)
  })

  it('sends the browser to sign in and back, with the return path encoded', () => {
    const s = useSessionStore()
    s.signIn('/m/inbox?q=from:acme&x=1')
    expect(assign).toHaveBeenCalledWith('/auth/login?return=%2Fm%2Finbox%3Fq%3Dfrom%3Aacme%26x%3D1')
    s.signIn()
    expect(assign).toHaveBeenLastCalledWith('/auth/login?return=%2Fm%2Finbox%3Fq%3D1')
  })

  it('signs out with the CSRF token, then follows the IdP end-session URL', async () => {
    stubServer((url) => (url.pathname === '/auth/logout' ? json({ end_session_url: 'https://idp.example/end?x=1' }) : json(ME)))
    const s = useSessionStore()
    await s.load()
    await s.signOut()
    const logout = calls.find((c) => c.url.endsWith('/auth/logout'))!
    expect(logout.method).toBe('POST')
    expect(logout.headers.get('X-CSRF-Token')).toBe('csrf-abc')
    expect(assign).toHaveBeenCalledWith('https://idp.example/end?x=1')
    expect(s.me).toBeNull()
    expect(s.status).toBe('anonymous')
  })

  it('still leaves when the server cannot be reached at sign-out', async () => {
    stubServer(() => json(ME))
    const s = useSessionStore()
    await s.load()
    vi.stubGlobal('fetch', async () => {
      throw new TypeError('offline')
    })
    await s.signOut()
    expect(assign).toHaveBeenCalledWith('/')
    expect(s.status).toBe('anonymous')
  })

  it('goes back to sign-in when a request finds the session gone', async () => {
    const { api } = await import('@/api/client')
    stubServer((url) => (url.pathname.endsWith('/me') ? json(ME) : json({ title: 'Unauthorized' }, 401)))
    const s = useSessionStore()
    await s.load()
    await api.GET('/meta')
    expect(s.status).toBe('anonymous')
    expect(assign).toHaveBeenCalledWith('/auth/login?return=%2Fm%2Finbox%3Fq%3D1')
  })
})
