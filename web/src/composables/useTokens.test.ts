import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { useTokens } from './useTokens'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function server(answer: (method: string, path: string, body: unknown) => Response | undefined) {
  const calls: string[] = []
  const f = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const body = ['POST', 'PATCH', 'PUT'].includes(req.method) ? await req.json().catch(() => undefined) : undefined
    const path = url.pathname.replace('/api/v1', '')
    calls.push(`${req.method} ${path}${url.search}`)
    return answer(req.method, path, body) ?? json({ detail: 'no route' }, 404)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

const token = (extra: object = {}) => ({ id: 1, name: 'Claude Code', prefix: 'frk_pat_ab12', scopes: ['mail:search'], restrictions: {}, created_at: '2027-01-01T00:00:00Z', ...extra })
const options = { enabled: true, max_lifetime_days: 365, allow_no_expiry: false, scopes: [{ name: 'mail:search', description: 'Search.', default: true }] }

describe('tokens', () => {
  it('lists the tokens with what the form offers', async () => {
    const { client } = server((m, p) => (m === 'GET' && p === '/tokens' ? json({ tokens: [token()], options }) : undefined))
    const t = useTokens(client)
    await t.load()
    expect(t.tokens.value.map((x) => x.name)).toEqual(['Claude Code'])
    expect(t.options.value?.max_lifetime_days).toBe(365)
    expect(t.error.value).toBeNull()
  })

  it('makes a token, hands the secret to the caller only, and reads the list again', async () => {
    const sent: unknown[] = []
    const { client, calls } = server((m, p, body) => {
      if (m === 'GET' && p === '/tokens') return json({ tokens: [token()], options })
      if (m === 'POST' && p === '/tokens') return sent.push(body), json({ ...token({ id: 2 }), secret: 'frk_pat_abcd' }, 201)
      return undefined
    })
    const t = useTokens(client)
    const made = await t.create({ name: 'x', scopes: ['mail:search'], restrictions: { exclude_bundles: ['security'] }, expires_in_days: 30 })
    expect(made?.secret).toBe('frk_pat_abcd')
    expect(sent).toEqual([{ name: 'x', scopes: ['mail:search'], restrictions: { exclude_bundles: ['security'] }, expires_in_days: 30 }])
    expect(calls).toEqual(['POST /tokens', 'GET /tokens'])
    // The secret is nowhere in the state.
    expect(JSON.stringify(t.tokens.value)).not.toContain('frk_pat_abcd')
  })

  it('edits a token: the name, fewer scopes, other restrictions', async () => {
    const sent: unknown[] = []
    const { client } = server((m, p, body) => {
      if (m === 'GET' && p === '/tokens') return json({ tokens: [token()], options })
      if (m === 'PATCH' && p === '/tokens/1') return sent.push(body), json(token({ name: 'Renamed' }))
      return undefined
    })
    const t = useTokens(client)
    expect((await t.update(1, { name: 'Renamed', scopes: ['mail:search'], restrictions: { not_before: '2024-01-01' } }))?.name).toBe('Renamed')
    expect(sent).toEqual([{ name: 'Renamed', scopes: ['mail:search'], restrictions: { not_before: '2024-01-01' } }])
  })

  it('rotates a token and gets a new secret', async () => {
    const { client, calls } = server((m, p) => {
      if (m === 'GET' && p === '/tokens') return json({ tokens: [token()], options })
      if (m === 'POST' && p === '/tokens/1/rotate') return json({ ...token(), secret: 'frk_pat_new' })
      return undefined
    })
    const t = useTokens(client)
    expect((await t.rotate(1))?.secret).toBe('frk_pat_new')
    expect(calls).toContain('POST /tokens/1/rotate')
  })

  it('revokes one token, and all of them', async () => {
    const { client, calls } = server((m, p) => {
      if (m === 'GET' && p === '/tokens') return json({ tokens: [token({ revoked_at: '2027-01-02T00:00:00Z' })], options })
      if (m === 'DELETE' && p === '/tokens/1') return new Response(null, { status: 204 })
      if (m === 'POST' && p === '/tokens/revoke-all') return json({ revoked: 3 })
      return undefined
    })
    const t = useTokens(client)
    expect(await t.revoke(1)).toBe(true)
    expect(t.tokens.value[0]?.revoked_at).toBeTruthy()
    expect(await t.revokeAll()).toBe(3)
    expect(calls.filter((c) => c === 'GET /tokens')).toHaveLength(2)
  })

  it('reads the activity of a token, and a later request wins over an earlier one', async () => {
    const call = (tool: string) => ({ at: '2027-01-02T10:00:00Z', tool, summary: 'query=x', results: 4, latency_ms: 12, ok: true })
    const { client, calls } = server((m, p) => (m === 'GET' && p === '/tokens/1/activity' ? json({ calls: [call('search_messages')] }) : m === 'GET' && p === '/tokens/2/activity' ? json({ calls: [call('get_message')] }) : undefined))
    const t = useTokens(client)
    const first = t.loadActivity(1)
    const second = t.loadActivity(2, 50)
    await Promise.all([first, second])
    expect(t.activity.value.map((c) => c.tool)).toEqual(['get_message'])
    expect(calls).toContain('GET /tokens/2/activity?limit=50')
    expect(t.activityLoading.value).toBe(false)
  })

  it('says what went wrong, and keeps the list it has', async () => {
    let fail = false
    const { client } = server((m, p) => {
      if (m === 'GET' && p === '/tokens') return json({ tokens: [token()], options })
      if (m === 'POST' && p === '/tokens' && fail) return json({ type: 'about:blank#validation', status: 400, detail: 'Give the token a name.' }, 400)
      return undefined
    })
    const t = useTokens(client)
    await t.load()
    fail = true
    expect(await t.create({ name: '', scopes: ['mail:search'], restrictions: {}, expires_in_days: 7 })).toBeNull()
    expect(t.error.value?.status).toBe(400)
    expect(t.error.value?.detail).toBe('Give the token a name.')
    expect(t.tokens.value).toHaveLength(1)
    t.clearError()
    expect(t.error.value).toBeNull()
  })

  it('reports a network failure', async () => {
    const client = createApi((async () => {
      throw new Error('down')
    }) as unknown as typeof fetch)
    const t = useTokens(client)
    await t.load()
    expect(t.error.value?.slug).toBe('network')
  })
})
