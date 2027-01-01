import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { applyAll, stageAll, undoAll } from './run'
import { parseChain } from './chain'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const known = { tags: ['Invoices'], cases: ['Bookkeeping'] }
const batch = (id: number, kind: string, state = 'staged') => ({ id, kind, state, selection: { query: 'from:acme' }, matched: 10, would_change: 8, changed: 0, drift: 0, samples: [], by_folder: [], created_at: 'x', expires_at: 'y', source: 'user' })

function server(fail?: string) {
  const calls: string[] = []
  let next = 10
  const f = vi.fn(async (req: Request) => {
    const path = new URL(req.url).pathname.replace('/api/v1', '')
    const body = req.method === 'POST' ? await req.json().catch(() => undefined) : undefined
    calls.push(`${path}${body ? ' ' + JSON.stringify(body) : ''}`)
    if (path === '/bulk') return json(batch(next++, body.action.kind), 201)
    const m = /^\/bulk\/(\d+)\/(apply|undo)$/.exec(path)
    if (m && path === fail) return json({ detail: 'broke' }, 500)
    if (m) return json(batch(Number(m[1]), 'x', m[2] === 'apply' ? 'applied' : 'undone'))
    return json({}, 404)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

describe('running a chain', () => {
  it('stages each action on the chain search, applies them in order, and undoes them last first', async () => {
    const { client, calls } = server()
    const chain = parseChain('from:acme › tag Invoices › case Bookkeeping', known)
    const staged = await stageAll(chain, client)
    expect(calls[0]).toBe('/bulk {"selection":{"query":"from:acme"},"action":{"kind":"tag.add","tag":"Invoices"}}')
    expect(calls[1]).toBe('/bulk {"selection":{"query":"from:acme"},"action":{"kind":"case.add","case":"Bookkeeping"}}')
    const done = await applyAll(staged, client)
    expect(done.map((s) => s.batch.state)).toEqual(['applied', 'applied'])
    await undoAll(done, client)
    expect(calls.slice(-2)).toEqual(['/bulk/11/undo', '/bulk/10/undo'])
  })

  it('undoes what was applied when a later step fails, so that a chain is all or nothing', async () => {
    const { client, calls } = server('/bulk/11/apply')
    const staged = await stageAll(parseChain('from:acme › tag Invoices › case Bookkeeping', known), client)
    await expect(applyAll(staged, client)).rejects.toThrow(/broke/)
    expect(calls.at(-1)).toBe('/bulk/10/undo')
  })
})
