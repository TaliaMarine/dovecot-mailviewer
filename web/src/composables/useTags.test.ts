import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { tagColor, tagQuery, useTags } from './useTags'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const batch = (extra: object = {}) => ({
  id: 5, kind: 'tag.add', tag: 'Taxes', state: 'staged', selection: { query: 'invoice' }, matched: 30, would_change: 27, changed: 0, drift: 0,
  created_at: '2026-12-10T10:00:00Z', expires_at: '2026-12-11T10:00:00Z', samples: [], by_folder: [], ...extra,
})

function server(answer: (method: string, path: string, body: unknown) => Response | undefined) {
  const calls: string[] = []
  const f = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const body = req.method === 'POST' || req.method === 'PATCH' ? await req.json().catch(() => undefined) : undefined
    calls.push(`${req.method} ${url.pathname.replace('/api/v1', '')}`)
    return answer(req.method, url.pathname.replace('/api/v1', ''), body) ?? json({ detail: 'no route' }, 404)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

describe('the query for a tag', () => {
  it('quotes names that need it', () => {
    expect(tagQuery('Taxes')).toBe('tag:Taxes')
    expect(tagQuery('2026 Taxes')).toBe('tag:"2026 Taxes"')
    expect(tagQuery('Clients/Acme')).toContain('Clients/Acme')
  })
})

describe('tags and bulk actions', () => {
  it('reads the tags with their counts', async () => {
    const { client } = server((m, p) => (m === 'GET' && p === '/tags' ? json({ tags: [{ id: 1, name: 'Taxes', count: 12, created_at: 'x' }] }) : undefined))
    const t = useTags(client)
    await t.load()
    expect(t.tags.value.map((x) => `${x.name}:${x.count}`)).toEqual(['Taxes:12'])
  })

  it('stages, applies and undoes, in that order, and reads the tags again after each change', async () => {
    const sent: unknown[] = []
    const { client, calls } = server((m, p, body) => {
      if (m === 'GET' && p === '/tags') return json({ tags: [] })
      if (m === 'POST' && p === '/bulk') return sent.push(body), json(batch(), 201)
      if (m === 'POST' && p === '/bulk/5/apply') return json(batch({ state: 'applied', changed: 27, drift: 1, matched: 31 }))
      if (m === 'POST' && p === '/bulk/5/undo') return json(batch({ state: 'undone' }))
      return undefined
    })
    const t = useTags(client)
    const st = await t.stage({ query: 'invoice' }, 'tag.add', 'Taxes')
    expect(st?.would_change).toBe(27)
    expect(sent).toEqual([{ selection: { query: 'invoice' }, action: { kind: 'tag.add', tag: 'Taxes' } }])
    const done = await t.apply(5)
    expect(done).toMatchObject({ state: 'applied', changed: 27, drift: 1 })
    expect((await t.undo(5))?.state).toBe('undone')
    expect(calls.filter((c) => c === 'GET /tags')).toHaveLength(2)
  })

  it('renames and recolours a tag, and deletes one, reading the list again after each', async () => {
    const sent: unknown[] = []
    const { client, calls } = server((m, p, body) => {
      if (m === 'GET' && p === '/tags') return json({ tags: [] })
      if (m === 'PATCH' && p === '/tags/4') return sent.push(body), json({ id: 4, name: 'Taxes 2026', color: 'hue-3', count: 12, created_at: 'x' })
      if (m === 'DELETE' && p === '/tags/4') return new Response(null, { status: 204 })
      return undefined
    })
    const t = useTags(client)
    expect((await t.update(4, { name: 'Taxes 2026', color: 'hue-3' }))?.name).toBe('Taxes 2026')
    expect(sent).toEqual([{ name: 'Taxes 2026', color: 'hue-3' }])
    expect(await t.remove(4)).toBe(true)
    expect(calls).toEqual(['PATCH /tags/4', 'GET /tags', 'DELETE /tags/4', 'GET /tags'])
  })

  it('maps a hue to a CSS variable and nothing else', () => {
    expect(tagColor('hue-3')).toBe('var(--frk-hue-3)')
    expect(tagColor('#ff0000')).toBeUndefined()
    expect(tagColor('')).toBeUndefined()
    expect(tagColor(undefined)).toBeUndefined()
  })

  it('keeps the server’s reason when a tag cannot be made', async () => {
    const { client } = server((m, p) => (m === 'POST' && p === '/tags' ? json({ detail: 'A tag with that name exists already.', status: 409, title: 'Conflict' }, 409) : undefined))
    const t = useTags(client)
    expect(await t.create('Taxes')).toBeNull()
    expect(t.error.value?.status).toBe(409)
  })

  it('drops the answer of a staging that has been replaced', async () => {
    let release: () => void = () => {}
    const slow = new Promise<void>((r) => (release = r))
    const { client } = server((m, p, body) => {
      if (m === 'POST' && p === '/bulk') return (body as { action: { tag: string } }).action.tag === 'First' ? undefined : json(batch({ tag: 'Second' }), 201)
      return undefined
    })
    const wrapped = createApi((async (req: Request) => {
      const clone = req.clone()
      const body = (await clone.json().catch(() => ({}))) as { action?: { tag?: string } }
      if (body.action?.tag === 'First') await slow
      return json(batch({ tag: body.action?.tag }), 201)
    }) as unknown as typeof fetch)
    void client
    const t = useTags(wrapped)
    const first = t.stage({ query: 'a' }, 'tag.add', 'First')
    const second = await t.stage({ query: 'a' }, 'tag.add', 'Second')
    release()
    await first
    expect(second?.tag).toBe('Second')
    expect(t.staged.value?.tag).toBe('Second')
  })
})
