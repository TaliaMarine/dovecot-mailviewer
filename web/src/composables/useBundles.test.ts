import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { bundleQuery, overrideNote, percent, useBundles, useMessageBundle } from './useBundles'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function server(answer: (method: string, path: string, body: unknown) => Response | undefined) {
  const calls: string[] = []
  const f = vi.fn(async (req: Request) => {
    const url = new URL(req.url)
    const body = req.method === 'PUT' ? await req.json().catch(() => undefined) : undefined
    const path = url.pathname.replace('/api/v1', '')
    calls.push(`${req.method} ${decodeURIComponent(path)}`)
    return answer(req.method, decodeURIComponent(path), body) ?? json({ detail: 'no route' }, 404)
  })
  return { client: createApi(f as unknown as typeof fetch), calls }
}

const entry = (name: string, label: string, count: number, automatic = true) => ({ name, label, about: '', count, automatic })

describe('bundle helpers', () => {
  it('writes the search for a bundle', () => {
    expect(bundleQuery('receipts')).toBe('bundle:receipts')
  })
  it('shows confidence as a percentage that is never a false 0 or 100', () => {
    expect(percent(0.934)).toBe(93)
    expect(percent(0.999)).toBe(99)
    expect(percent(0.001)).toBe(1)
    expect(percent(1)).toBe(100)
  })
  it('says what a correction did', () => {
    expect(overrideNote({ sender: 'a@b.example', matched: 5, changed: 4 }, 'Human')).toBe('Mail from a@b.example is in Human. 4 messages changed.')
    expect(overrideNote({ sender: 'a@b.example', matched: 1, changed: 1 }, 'Human')).toContain('1 message changed')
    expect(overrideNote({ sender: 'a@b.example', matched: 1, changed: 0 }, 'Human')).toContain('No message changed')
  })
})

describe('the bundle list', () => {
  it('reads the bundles with their counts and what still waits to be sorted', async () => {
    const { client } = server((m, p) =>
      m === 'GET' && p === '/bundles' ? json({ bundles: [entry('human', 'Human', 12), entry('personal', 'Personal', 0, false)], pending: 40 }) : undefined,
    )
    const b = useBundles(client)
    await b.load()
    expect(b.bundles.value.map((x) => `${x.name}:${x.count}`)).toEqual(['human:12', 'personal:0'])
    expect(b.pending.value).toBe(40)
  })

  it('keeps what it shows when reading fails, and says why', async () => {
    const { client } = server((m, p) => (m === 'GET' && p === '/bundles' ? json({ bundles: [entry('human', 'Human', 1)], pending: 0 }) : undefined))
    const b = useBundles(client)
    await b.load()
    const failing = server(() => json({ title: 'x', status: 500, detail: 'broken' }, 500))
    const again = useBundles(failing.client)
    again.bundles.value = b.bundles.value
    await again.load()
    expect(again.bundles.value).toHaveLength(1)
    expect(again.error.value).not.toBeNull()
  })
})

describe('the bundle of a message', () => {
  const mb = { bundle: 'receipts', label: 'Receipts and invoices', confidence: 0.93, why: ['“invoice” in the subject'], source: 'rules', sender: 'billing@acme.example', overridden: false, scored_at: 'x' }

  it('reads it, and treats "no bundle yet" as none rather than a failure', async () => {
    const { client } = server((m, p) => (m === 'GET' && p === '/messages/ok/bundle' ? json(mb) : m === 'GET' && p === '/messages/new/bundle' ? json({ detail: 'not yet' }, 404) : undefined))
    const b = useMessageBundle(client)
    await b.load('ok')
    expect(b.bundle.value?.bundle).toBe('receipts')
    await b.load('new')
    expect(b.bundle.value).toBeNull()
    expect(b.error.value).toBeNull()
    await b.load(null)
    expect(b.bundle.value).toBeNull()
  })

  it('drops an answer for a message that is no longer the open one', async () => {
    let release: (r: Response) => void = () => {}
    const slow = new Promise<Response>((res) => (release = res))
    const f = vi.fn(async (req: Request) => (req.url.includes('/first/') ? slow : json({ ...mb, bundle: 'human' })))
    const b = useMessageBundle(createApi(f as unknown as typeof fetch))
    const first = b.load('first')
    await b.load('second')
    release(json(mb))
    await first
    expect(b.bundle.value?.bundle).toBe('human')
  })

  it('sets and clears a correction for a sender, sending the address in the path', async () => {
    const sent: unknown[] = []
    const { client, calls } = server((m, p, body) => {
      if (m === 'PUT' && p === '/bundles/overrides/writer@letters.example') return sent.push(body), json({ sender: 'writer@letters.example', bundle: 'human', matched: 3, changed: 3 })
      if (m === 'DELETE' && p === '/bundles/overrides/writer@letters.example') return json({ sender: 'writer@letters.example', bundle: 'newsletters', matched: 3, changed: 3 })
      return undefined
    })
    const b = useMessageBundle(client)
    expect((await b.set('writer@letters.example', 'human'))?.changed).toBe(3)
    expect(sent).toEqual([{ bundle: 'human' }])
    expect((await b.clear('writer@letters.example'))?.bundle).toBe('newsletters')
    expect(calls).toEqual(['PUT /bundles/overrides/writer@letters.example', 'DELETE /bundles/overrides/writer@letters.example'])
  })

  it('keeps the server’s reason when a correction is refused', async () => {
    const { client } = server(() => json({ title: 'Bad Request', status: 400, detail: 'Write one email address, such as name@example.org.' }, 400))
    const b = useMessageBundle(client)
    expect(await b.set('nope', 'human')).toBeNull()
    expect(b.error.value?.detail).toContain('one email address')
  })
})
