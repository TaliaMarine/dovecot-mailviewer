import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { ATTACHMENT_LAYOUTS, EXPORT_FORMATS, exportDownloadUrl, useExports } from './useExports'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const item = (state: string, extra: object = {}) => ({
  id: 3, format: 'mbox', selection: { query: 'tag:x' }, options: {}, state, total: 100, done: state === 'done' ? 100 : 40, missing: 0,
  created_at: '2026-12-10T10:00:00Z', expires_at: '2026-12-13T10:00:00Z', ...extra,
})

afterEach(() => vi.useRealTimers())

describe('exports', () => {
  it('names the download of a finished export', () => {
    expect(exportDownloadUrl(7)).toBe('/api/v1/exports/7/download')
  })

  it('starts an export and keeps reading it while it is written, then stops', async () => {
    vi.useFakeTimers()
    const states = ['running', 'running', 'done']
    let reads = 0
    const sent: unknown[] = []
    const client = createApi((async (req: Request) => {
      const url = new URL(req.url)
      if (req.method === 'POST' && url.pathname.endsWith('/exports')) {
        sent.push(await req.json())
        return json(item('queued'), 202)
      }
      if (url.pathname.endsWith('/exports')) {
        const state = states[Math.min(reads++, states.length - 1)]!
        return json({ exports: [item(state)] })
      }
      return json({}, 404)
    }) as unknown as typeof fetch)
    const x = useExports(client, 1000)
    const made = await x.create({ query: 'tag:x' }, 'mbox')
    expect(made?.state).toBe('queued')
    expect(sent).toEqual([{ selection: { query: 'tag:x' }, format: 'mbox' }])
    expect(x.exports.value[0]?.state).toBe('running')
    await vi.advanceTimersByTimeAsync(1000)
    expect(x.exports.value[0]?.state).toBe('running')
    await vi.advanceTimersByTimeAsync(1000)
    expect(x.exports.value[0]?.state).toBe('done')
    const readsWhenDone = reads
    await vi.advanceTimersByTimeAsync(10_000)
    expect(reads).toBe(readsWhenDone) // nothing is read again once nothing is being written
  })

  it('offers every format the server writes, and the layouts of the attachments zip', () => {
    expect(EXPORT_FORMATS.map((f) => f.id)).toEqual(['eml-zip', 'mbox', 'csv', 'json', 'xlsx', 'maildir-zip', 'attachments-zip', 'pdf'])
    expect(ATTACHMENT_LAYOUTS.map((l) => l.id)).toEqual(['flat', 'by-message'])
    expect(EXPORT_FORMATS.every((f) => f.label && f.hint)).toBe(true)
  })

  it('sends the options of a format only when it has some', async () => {
    const sent: unknown[] = []
    const client = createApi((async (req: Request) => {
      if (req.method === 'POST') {
        sent.push(await req.json())
        return json(item('queued', { format: 'attachments-zip', options: { layout: 'by-message' } }), 202)
      }
      return json({ exports: [] })
    }) as unknown as typeof fetch)
    const x = useExports(client)
    await x.create({ query: 'has:attachment' }, 'attachments-zip', { layout: 'by-message' })
    expect(sent).toEqual([{ selection: { query: 'has:attachment' }, format: 'attachments-zip', options: { layout: 'by-message' } }])
  })

  it('keeps the server’s reason when an export cannot be started', async () => {
    const client = createApi((async () => json({ detail: 'The selection holds more messages than one export may. Narrow the search.', status: 413, title: 'Payload Too Large' }, 413)) as unknown as typeof fetch)
    const x = useExports(client)
    expect(await x.create({ query: 'a' }, 'csv')).toBeNull()
    expect(x.error.value?.status).toBe(413)
  })
})
