import { describe, expect, it } from 'vitest'
import { createApi } from '@/api/client'
import { useNotes } from './useNotes'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function server(answer: (method: string, path: string, body: unknown) => Response | undefined) {
  return createApi((async (req: Request) => {
    const url = new URL(req.url)
    const body = req.method === 'PUT' ? await req.json() : undefined
    return answer(req.method, decodeURIComponent(url.pathname.replace('/api/v1', '')), body) ?? json({ detail: 'no route' }, 404)
  }) as unknown as typeof fetch)
}

describe('the note of a message', () => {
  it('is empty, without an error, when the message has none', async () => {
    const n = useNotes(server(() => json({ detail: 'This message has no note.', status: 404, title: 'Not Found' }, 404)))
    await n.load('msg_a')
    expect(n.note.value).toBeNull()
    expect(n.error.value).toBeNull()
  })

  it('is read, written and deleted by the message id', async () => {
    const seen: string[] = []
    const n = useNotes(
      server((m, p, body) => {
        seen.push(`${m} ${p}`)
        if (m === 'GET') return json({ text: 'call them', updated_at: '2026-12-10T09:00:00Z' })
        if (m === 'PUT') return json({ text: (body as { text: string }).text, updated_at: '2026-12-10T10:00:00Z' })
        if (m === 'DELETE') return new Response(null, { status: 204 })
        return undefined
      }),
    )
    await n.load('msg_a')
    expect(n.note.value?.text).toBe('call them')
    expect(await n.save('msg_a', 'call them on Monday')).toBe(true)
    expect(n.note.value?.text).toBe('call them on Monday')
    expect(await n.remove('msg_a')).toBe(true)
    expect(n.note.value).toBeNull()
    expect(seen).toEqual(['GET /messages/msg_a/note', 'PUT /messages/msg_a/note', 'DELETE /messages/msg_a/note'])
  })

  it('drops the answer for a message that is no longer the open one', async () => {
    let release: () => void = () => {}
    const slow = new Promise<void>((r) => (release = r))
    const n = useNotes(
      createApi((async (req: Request) => {
        const id = new URL(req.url).pathname.split('/')[4]
        if (id === 'first') await slow
        return json({ text: `note of ${id}`, updated_at: 'x' })
      }) as unknown as typeof fetch),
    )
    const first = n.load('first')
    await n.load('second')
    release()
    await first
    expect(n.note.value?.text).toBe('note of second')
  })

  it('says why a note could not be saved', async () => {
    const n = useNotes(server(() => json({ detail: 'Write something, up to 20,000 characters.', status: 400, title: 'Bad Request' }, 400)))
    expect(await n.save('msg_a', 'x')).toBe(false)
    expect(n.error.value?.status).toBe(400)
  })
})
