import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { useIgnore } from './useIgnore'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function server(route: (method: string, path: string, body: string) => Response) {
  const calls: string[] = []
  const f = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const body = req.method === 'GET' || req.method === 'DELETE' ? '' : await req.text()
    calls.push(`${req.method} ${url.pathname.replace('/api/v1', '')}`)
    return route(req.method, url.pathname, body)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

describe('the ignore calls', () => {
  it('a rule is previewed without changing anything, then made, and the list is read again', async () => {
    const { client, calls } = server((method, path) => {
      if (method === 'POST' && path.endsWith('/preview')) return json({ count: 2, sample: [], mailboxes: ['INBOX'] })
      if (method === 'POST') return json({ id: 3, name: 'from:acme', query: 'from:acme', active: true, created_at: '2026-12-07T10:00:00Z', matches: 2 }, 201)
      return json({ rules: [{ id: 3, name: 'from:acme', query: 'from:acme', active: true, created_at: '2026-12-07T10:00:00Z', matches: 2 }] })
    })
    const ig = useIgnore(client)
    const p = await ig.preview('from:acme')
    expect(p?.count).toBe(2)
    expect(calls).toEqual(['POST /ignore/rules/preview'])
    const made = await ig.createRule('from:acme')
    expect(made?.id).toBe(3)
    expect(calls).toEqual(['POST /ignore/rules/preview', 'POST /ignore/rules', 'GET /ignore/rules'])
    expect(ig.rules.value.map((r) => r.name)).toEqual(['from:acme'])
  })

  it('a message is hidden with a 204, and shown again with the exception the server reports', async () => {
    const { client } = server((method) => (method === 'PUT' ? new Response(null, { status: 204 }) : json({ exception: true })))
    const ig = useIgnore(client)
    expect(await ig.ignoreMessage('msg_x')).toBe(true)
    expect(await ig.restoreMessage('msg_x')).toEqual({ exception: true })
    expect(ig.error.value).toBeNull()
  })

  it('a refusal is reported as the server words it, and the call says it did not happen', async () => {
    const { client } = server(() => json({ type: 'about:blank', title: 'Bad Request', status: 400, detail: 'a rule cannot use is:ignored or in:ignored: a rule is what hides mail (character 1)' }, 400))
    const ig = useIgnore(client)
    expect(await ig.createRule('in:ignored')).toBeNull()
    expect(ig.error.value?.status).toBe(400)
    expect(ig.error.value?.detail).toContain('is what hides mail')
  })

  it('a message the index does not hold is reported, not hidden', async () => {
    const { client } = server(() => json({ type: 'about:blank#message-not-found', title: 'Not Found', status: 404, detail: 'That message is not in the index.' }, 404))
    const ig = useIgnore(client)
    expect(await ig.ignoreMessage('msg_y')).toBe(false)
    expect(ig.error.value?.status).toBe(404)
  })

  it('deleting a rule reports what it was hiding before and after', async () => {
    const { client } = server((method) => (method === 'DELETE' ? json({ hidden_before: 5, hidden_after: 1 }) : json({ rules: [] })))
    const ig = useIgnore(client)
    expect(await ig.deleteRule(3)).toEqual({ hidden_before: 5, hidden_after: 1 })
    expect(ig.rules.value).toEqual([])
  })

  it('a network failure is a problem to show, not an exception', async () => {
    const f = vi.fn(async () => {
      throw new TypeError('offline')
    })
    const ig = useIgnore(createApi(f as unknown as typeof fetch))
    expect(await ig.preview('budget')).toBeNull()
    expect(ig.error.value?.slug).toBe('network')
  })
})
