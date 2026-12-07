import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { sparkHeights, useLenses } from './useLenses'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const lens = (id: number, extra: object = {}) => ({ id, name: `Lens ${id}`, query: 'from:acme', count: 3, new: 1, weeks: Array(12).fill(0), created_at: '2026-12-07T10:00:00Z', ...extra })

function server(route: (method: string, path: string) => Response) {
  const calls: string[] = []
  const f = vi.fn(async (req: Request) => {
    const path = new URL(req.url).pathname.replace('/api/v1', '')
    calls.push(`${req.method} ${path}`)
    return route(req.method, path)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

describe('the sparkline', () => {
  it('draws each week as a share of the busiest, and a week with mail is never invisible', () => {
    expect(sparkHeights([0, 1, 10], 16)).toEqual([0, 2, 16])
    expect(sparkHeights([4, 8], 16)).toEqual([8, 16])
  })

  it('draws nothing for a lens with no mail', () => {
    expect(sparkHeights([0, 0, 0], 16)).toEqual([0, 0, 0])
    expect(sparkHeights([], 16)).toEqual([])
  })
})

describe('the lenses', () => {
  it('are read with their counts, and made, then read again', async () => {
    const { client, calls } = server((method, path) => {
      if (method === 'POST') return json(lens(2, { name: 'Acme' }), 201)
      if (path === '/lenses') return json({ lenses: [lens(1), lens(2)] })
      return json({}, 404)
    })
    const l = useLenses(client)
    await l.load()
    expect(l.lenses.value.map((x) => x.id)).toEqual([1, 2])
    const made = await l.create('Acme', 'from:acme')
    expect(made?.name).toBe('Acme')
    expect(calls).toEqual(['GET /lenses', 'POST /lenses', 'GET /lenses'])
  })

  it('a refused lens leaves the server’s reason, and nothing is added', async () => {
    const { client, calls } = server(() => json({ type: 'about:blank', title: 'Bad Request', status: 400, detail: 'this lens refers back to itself: a → b → a (character 1)' }, 400))
    const l = useLenses(client)
    expect(await l.create('A', 'lens:B')).toBeNull()
    expect(l.error.value?.detail).toContain('a → b → a')
    expect(calls).toEqual(['POST /lenses'])
  })

  it('a name that is taken is a 409 to show', async () => {
    const { client } = server(() => json({ type: 'about:blank', title: 'Conflict', status: 409, detail: 'A lens with that name exists already.' }, 409))
    const l = useLenses(client)
    expect(await l.create('Acme', 'x')).toBeNull()
    expect(l.error.value?.status).toBe(409)
  })

  it('looking at a lens replaces it with the server’s count, and only that one', async () => {
    const { client } = server((method, path) => {
      if (method === 'POST') return json(lens(2, { new: 0 }))
      return json({ lenses: [lens(1), lens(2)] })
      void path
    })
    const l = useLenses(client)
    await l.load()
    await l.viewed(2)
    expect(l.lenses.value.map((x) => x.new)).toEqual([1, 0])
  })

  it('deleting reads the list again, and a failure keeps what is shown', async () => {
    let fail = false
    const { client } = server((method) => {
      if (method === 'DELETE') return fail ? json({ type: 'about:blank', title: 'Not Found', status: 404, detail: 'There is no such lens.' }, 404) : new Response(null, { status: 204 })
      return json({ lenses: [lens(1)] })
    })
    const l = useLenses(client)
    await l.load()
    expect(await l.remove(1)).toBe(true)
    fail = true
    expect(await l.remove(1)).toBe(false)
    expect(l.error.value?.status).toBe(404)
    expect(l.lenses.value).toHaveLength(1)
  })

  it('the templates are read once', async () => {
    const { client } = server(() => json({ templates: [{ name: 'Large mail', query: 'size:>5MB' }] }))
    const l = useLenses(client)
    await l.loadTemplates()
    expect(l.templates.value[0]?.query).toBe('size:>5MB')
  })
})
