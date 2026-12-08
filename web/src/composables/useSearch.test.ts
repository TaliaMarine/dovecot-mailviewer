import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { hitRow, useSearch } from './useSearch'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const hit = (n: number, extra: object = {}) => ({
  id: n, subject: `Subject ${n}`, from: { name: `Sender ${n}`, address: `s${n}@x.example` }, sent_at: '2025-03-02T10:00:00Z',
  received_at: '2025-03-02T10:00:00Z', snippet: `snippet ${n}`, has_attachments: n === 1, mailbox: 'INBOX', uid: n,
  message_id: `msg_${n}`, seen: n % 2 === 0, read: n % 2 === 0, flagged: n === 1, answered: false, rank: 1, ...extra,
})

const facets = (total: number) => ({
  total, mailboxes: [{ name: 'INBOX', count: total }], attachments: { with: 1, without: total - 1 },
})

interface Route { q: string; path: string; body: unknown; status?: number; delay?: Promise<void> }

/**
 * A fake server for the search endpoints. `answer` decides each response from the path and the query text, so a test
 * can make one answer slower than another.
 */
function server(answer: (path: string, q: string) => Route | undefined) {
  const seen: string[] = []
  const f = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const q = url.searchParams.get('q') ?? ''
    seen.push(`${url.pathname.replace('/api/v1', '')}?q=${q}`)
    const r = answer(url.pathname, q)
    if (!r) return json({ detail: 'no route' }, 404)
    if (r.delay) await r.delay
    return json(r.body, r.status ?? 200)
  })
  return { client: createApi(f as unknown as typeof fetch), calls: f, seen }
}

function ok(q: string) {
  return server((path, query) => {
    if (query !== q) return undefined
    if (path === '/api/v1/search') return { q, path, body: { hits: [hit(1), hit(2)] } }
    if (path === '/api/v1/search/facets') return { q, path, body: facets(2) }
    if (path === '/api/v1/search/histogram') return { q, path, body: { buckets: [{ month: '2025-03', count: 2 }] } }
    return undefined
  })
}

describe('hits as list rows', () => {
  it('shows the sender, subject, snippet, state and the id that opens the message', () => {
    const row = hitRow(hit(4, { read: false, flagged: true, has_attachments: true }) as never)
    expect(row).toMatchObject({ id: 'msg_4', fromName: 'Sender 4', subject: 'Subject 4', snippet: 'snippet 4', seen: false, flagged: true, hasAttachments: true })
    expect(row.date).toBe(Date.parse('2025-03-02T10:00:00Z'))
  })

  it('carries the marked parts of the subject and the snippet, when the server sent them', () => {
    expect(hitRow(hit(5) as never).snippetParts).toBeUndefined()
    const row = hitRow(
      hit(5, { subject_parts: [{ text: 'The ' }, { text: 'invoice', match: true }], snippet_parts: [{ text: 'pay ' }, { text: '4471', match: true }] }) as never,
    )
    expect(row.subjectParts).toEqual([{ text: 'The ' }, { text: 'invoice', match: true }])
    expect(row.snippetParts?.[1]).toEqual({ text: '4471', match: true })
  })

  it('says why a hit is hidden, when it is', () => {
    expect(hitRow(hit(6) as never).hiddenBy).toBeUndefined()
    expect(hitRow(hit(6, { ignored_by_hand: true }) as never).hiddenBy).toBe('by hand')
    expect(hitRow(hit(6, { ignored_by: ['Acme', 'Old'] }) as never).hiddenBy).toBe('rule Acme, rule Old')
    expect(hitRow(hit(6, { ignored_by_hand: true, ignored_by: ['Acme'] }) as never).hiddenBy).toBe('by hand, rule Acme')
  })

  it('names a sender by address when there is no name, and a message with no subject', () => {
    const row = hitRow(hit(5, { from: { address: 'x@y.example' }, subject: '' }) as never)
    expect(row.fromName).toBe('x@y.example')
    expect(row.subject).toBe('(no subject)')
  })
})

describe('running a search', () => {
  it('asks for the hits, the facets and the timeline together, and keeps them', async () => {
    const { client, seen } = ok('budget')
    const s = useSearch(client)
    await s.run('budget')
    expect(s.active.value).toBe(true)
    expect(s.hits.value.map((r) => r.id)).toEqual(['msg_1', 'msg_2'])
    expect(s.total.value).toBe(2)
    expect(s.facets.value?.mailboxes[0]?.name).toBe('INBOX')
    expect(s.buckets.value).toEqual([{ month: '2025-03', count: 2 }])
    expect(seen.sort()).toEqual(['/search/facets?q=budget', '/search/histogram?q=budget', '/search/parse?q=budget', '/search?q=budget'])
    expect(s.error.value).toBeNull()
  })

  it('asks for one row for each conversation or sender when told to, and shows how many match', async () => {
    const urls: string[] = []
    const client = createApi((async (req: Request) => {
      const url = new URL(req.url)
      urls.push(url.pathname.replace('/api/v1', '') + url.search)
      if (url.pathname.endsWith('/search')) return json({ hits: [hit(1, { group_count: 4 }), hit(2, { group_count: 1 })] })
      if (url.pathname.endsWith('/facets')) return json(facets(5))
      return json({ buckets: [] })
    }) as unknown as typeof fetch)
    const s = useSearch(client)
    await s.run('plan')
    expect(urls.find((u) => u.startsWith('/search?'))).not.toContain('group=')
    await s.setGroup('thread')
    expect(urls.filter((u) => u.startsWith('/search?')).at(-1)).toContain('group=thread')
    expect(s.hits.value[0]?.groupCount).toBe(4)
    expect(s.hits.value[1]?.groupCount).toBeUndefined()
    await s.setGroup('messages')
    expect(urls.filter((u) => u.startsWith('/search?')).at(-1)).not.toContain('group=')
  })

  it('shows the server’s reason when it refuses the query, and no results', async () => {
    const reason = 'the tag: search is not available yet (character 8)'
    const { client } = server((path, q) => ({ q, path, status: 400, body: { type: 'about:blank', title: 'Bad Request', status: 400, detail: reason } }))
    const s = useSearch(client)
    await s.run('budget tag:x')
    expect(s.error.value?.status).toBe(400)
    expect(s.error.value?.detail).toBe(reason)
    expect(s.hits.value).toEqual([])
    expect(s.facets.value).toBeNull()
  })

  it('an empty query is no search: it asks the server nothing', async () => {
    const { client, calls } = ok('x')
    const s = useSearch(client)
    await s.run('   ')
    expect(s.active.value).toBe(false)
    expect(calls).not.toHaveBeenCalled()
  })

  it('drops an answer that is for a query the person has since changed', async () => {
    let release!: () => void
    const slow = new Promise<void>((r) => (release = r))
    const { client } = server((path, query) => {
      if (path !== '/api/v1/search') return path.endsWith('facets') ? { q: query, path, body: facets(1) } : { q: query, path, body: { buckets: [] } }
      if (query === 'first') return { q: query, path, body: { hits: [hit(9)] }, delay: slow }
      return { q: query, path, body: { hits: [hit(1)] } }
    })
    const s = useSearch(client)
    const first = s.run('first')
    await s.run('second')
    release()
    await first
    expect(s.query.value).toBe('second')
    expect(s.hits.value.map((r) => r.id)).toEqual(['msg_1'])
  })

  it('clearing the search goes back to the folder view', async () => {
    const { client } = ok('budget')
    const s = useSearch(client)
    await s.run('budget')
    await s.clear()
    expect(s.active.value).toBe(false)
    expect(s.hits.value).toEqual([])
    expect(s.text.value).toBe('')
  })
})

describe('facets and the timeline edit the query, then search again', () => {
  it('a folder term is added, and taken out again', async () => {
    const { client, seen } = server((path, q) => {
      if (path === '/api/v1/search') return { q, path, body: { hits: [] } }
      if (path.endsWith('facets')) return { q, path, body: facets(0) }
      return { q, path, body: { buckets: [] } }
    })
    const s = useSearch(client)
    await s.run('budget')
    await s.toggleFolder('Archive')
    expect(s.query.value).toBe('budget in:Archive')
    await s.toggleFolder('archive')
    expect(s.query.value).toBe('budget')
    expect(seen).toContain('/search?q=budget in:Archive')
  })

  it('the timeline month replaces the date terms', async () => {
    const { client } = server((path, q) => ({ q, path, body: path.endsWith('facets') ? facets(0) : path.endsWith('histogram') ? { buckets: [] } : { hits: [] } }))
    const s = useSearch(client)
    await s.run('budget after:2019-01-01')
    await s.chooseTimelineMonth('2025-03')
    expect(s.query.value).toBe('budget date:2025-03')
  })
})

describe('the indexing notice', () => {
  it('says whether the index is still being built, and does not fail the search when it cannot say', async () => {
    const indexing = server((path) => (path === '/api/v1/sync' ? { q: '', path, body: { indexing: true, mailboxes: [] } } : undefined))
    const s = useSearch(indexing.client)
    await s.refreshIndexing()
    expect(s.indexing.value).toBe(true)

    const broken = server(() => undefined)
    const t = useSearch(broken.client)
    await t.refreshIndexing()
    expect(t.indexing.value).toBe(false)
  })
})
