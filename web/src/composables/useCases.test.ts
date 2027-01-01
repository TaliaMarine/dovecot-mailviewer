import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { caseQuery, useCases } from './useCases'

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

const kase = (extra: object = {}) => ({ id: 1, name: 'Landlord', description: '', status: 'open', count: 3, created_at: 'x', updated_at: 'x', ...extra })
const batch = (extra: object = {}) => ({
  id: 7, kind: 'case.add', case: 'Landlord', source: 'user', state: 'staged', selection: { query: 'lease' }, matched: 9, would_change: 9, changed: 0, drift: 0,
  created_at: 'x', expires_at: 'y', samples: [], by_folder: [], ...extra,
})

describe('the query for a case', () => {
  it('quotes names that need it', () => {
    expect(caseQuery('Bookkeeping')).toBe('case:Bookkeeping')
    expect(caseQuery('Dispute with the landlord')).toBe('case:"Dispute with the landlord"')
  })
})

describe('cases', () => {
  it('lists, makes and closes cases, reading the list again after each change', async () => {
    const sent: unknown[] = []
    const { client, calls } = server((m, p, body) => {
      if (m === 'GET' && p === '/cases') return json({ cases: [kase()] })
      if (m === 'POST' && p === '/cases') return sent.push(body), json(kase({ id: 2, name: 'New' }), 201)
      if (m === 'PATCH' && p === '/cases/1') return sent.push(body), json(kase({ status: 'closed' }))
      return undefined
    })
    const c = useCases(client)
    await c.load()
    expect(c.cases.value.map((x) => x.name)).toEqual(['Landlord'])
    expect((await c.create('New'))?.id).toBe(2)
    expect((await c.update(1, { status: 'closed' }))?.status).toBe('closed')
    expect(sent).toEqual([{ name: 'New', description: '' }, { status: 'closed' }])
    expect(calls.filter((x) => x === 'GET /cases')).toHaveLength(3)
  })

  it('stages a selection for a case, applies it and undoes it through the bulk endpoints', async () => {
    const sent: unknown[] = []
    const { client } = server((m, p, body) => {
      if (m === 'GET' && p === '/cases') return json({ cases: [] })
      if (m === 'POST' && p === '/bulk') return sent.push(body), json(batch(), 201)
      if (m === 'POST' && p === '/bulk/7/apply') return json(batch({ state: 'applied', changed: 9 }))
      if (m === 'POST' && p === '/bulk/7/undo') return json(batch({ state: 'undone' }))
      return undefined
    })
    const c = useCases(client)
    expect((await c.stage({ query: 'lease' }, 'case.add', 'Landlord'))?.would_change).toBe(9)
    expect(sent).toEqual([{ selection: { query: 'lease' }, action: { kind: 'case.add', case: 'Landlord' } }])
    expect((await c.apply(7))?.changed).toBe(9)
    expect((await c.undo(7))?.state).toBe('undone')
  })

  it('reads a timeline, and writes a note and reads the timeline again', async () => {
    const { client, calls } = server((m, p) => {
      if (m === 'GET' && p === '/cases/1/timeline') return json({ case: kase(), items: [], gaps: [], hidden: 0 })
      if (m === 'PUT' && p === '/cases/1/items/9/note') return new Response(null, { status: 204 })
      return undefined
    })
    const c = useCases(client)
    await c.loadTimeline(1)
    expect(c.timeline.value?.case.name).toBe('Landlord')
    expect(await c.setNote(1, 9, 'sent on the 3rd')).toBe(true)
    expect(calls.filter((x) => x.startsWith('GET /cases/1/timeline'))).toHaveLength(2)
  })

  it('keeps the reason when something fails', async () => {
    const { client } = server((m, p) => (m === 'POST' && p === '/cases' ? json({ title: 'Conflict', status: 409, detail: 'A case with that name exists already.' }, 409) : undefined))
    const c = useCases(client)
    expect(await c.create('Landlord')).toBeNull()
    expect(c.error.value?.detail).toContain('exists already')
  })
})
