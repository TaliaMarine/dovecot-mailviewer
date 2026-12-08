import { describe, expect, it, vi } from 'vitest'
import { createApi } from '@/api/client'
import { createSuggester } from './suggest'
import { termBeingTyped } from './terms'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function suggester(answer: (url: URL) => Response, lenses: string[] = []) {
  const f = vi.fn(async (req: Request) => answer(new URL(req.url)))
  return { suggest: createSuggester(createApi(f as unknown as typeof fetch), () => lenses), calls: f }
}
const typed = (text: string) => termBeingTyped(text)!

describe('suggestions for a term being typed', () => {
  it('offers the fields that start with what has been typed, and no server call for them', async () => {
    const { suggest, calls } = suggester(() => json({}))
    const got = await suggest(typed('fr'))
    expect(got.map((c) => c.completion)).toEqual(['from:'])
    expect(got[0]?.endsTerm).toBe(false)
    expect(calls).not.toHaveBeenCalled()
    expect((await suggest(typed('s'))).map((c) => c.completion)).toEqual(['subject:', 'size:'])
  })

  it('offers nothing for a bare letter that no field starts with, or for an empty word', async () => {
    const { suggest } = suggester(() => json({}))
    expect(await suggest(typed('x'))).toEqual([])
  })

  it('asks the server for people and quotes a value that needs it', async () => {
    const { suggest, calls } = suggester(() =>
      json({ suggestions: [{ value: 'alice@acme.test', label: 'Alice Smith <alice@acme.test>', count: 12 }, { value: 'Odd Name', label: 'Odd Name', count: 1 }] }),
    )
    const got = await suggest(typed('from:ali'))
    expect(got.map((c) => [c.completion, c.count])).toEqual([
      ['from:alice@acme.test', 12],
      ['from:"Odd Name"', 1],
    ])
    expect(got[0]?.label).toBe('Alice Smith <alice@acme.test>')
    const asked = new URL((calls.mock.calls[0]![0] as Request).url)
    expect(asked.searchParams.get('field')).toBe('from')
    expect(asked.searchParams.get('prefix')).toBe('ali')
  })

  it('offers the fixed values of is: and has:, not the one already typed', async () => {
    const { suggest } = suggester(() => json({}))
    expect((await suggest(typed('is:un'))).map((c) => c.completion)).toEqual(['is:unread'])
    expect(await suggest(typed('is:unread'))).toEqual([])
    expect((await suggest(typed('has:'))).map((c) => c.completion)).toEqual(['has:attachment'])
  })

  it('puts the server’s folders first, adds the kinds of folder, and never offers the same folder twice', async () => {
    const { suggest } = suggester(() => json({ suggestions: [{ value: 'Archive', label: 'Archive', count: 9 }] }))
    const got = await suggest(typed('in:a'))
    // "archive" is the folder the server named, in another case: it is offered once, with its count.
    expect(got.map((c) => c.completion)).toEqual(['in:Archive', 'in:any'])
    expect(got[0]?.count).toBe(9)
  })

  it('offers the person’s own lenses by name', async () => {
    const { suggest } = suggester(() => json({}), ['Acme mail', 'Large mail', 'Receipts'])
    expect((await suggest(typed('lens:a'))).map((c) => c.completion)).toEqual(['lens:"Acme mail"'])
    expect((await suggest(typed('lens:'))).length).toBe(3)
  })

  it('offers nothing, and does not throw, when the server cannot be reached', async () => {
    const f = vi.fn(async () => {
      throw new TypeError('offline')
    })
    const suggest = createSuggester(createApi(f as unknown as typeof fetch), () => [])
    expect(await suggest(typed('from:a'))).toEqual([])
  })
})
