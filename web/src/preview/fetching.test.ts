import { afterEach, describe, expect, it, vi } from 'vitest'
import { PreviewFailure, attachmentTextUrl, attachmentUrl, decodeText, failureWords, fetchBytes, fetchExtractedText, fetchText, parseDelimited, parseExtracted, readCapped } from './fetching'

const bytesOf = (s: string) => new TextEncoder().encode(s)
afterEach(() => vi.unstubAllGlobals())

function stub(res: Response | (() => Response)) {
  const fn = vi.fn(async () => (typeof res === 'function' ? res() : res))
  vi.stubGlobal('fetch', fn)
  return fn
}

describe('addresses', () => {
  it('names one attachment, and its text, escaping the id', () => {
    expect(attachmentUrl('msg_a/b c', 2)).toBe('/api/v1/messages/msg_a%2Fb%20c/attachments/2')
    expect(attachmentTextUrl('msg_x', 0)).toBe('/api/v1/messages/msg_x/attachments/0/text')
  })
})

describe('what went wrong, in words', () => {
  it('says so for each kind of failure, with what to do', () => {
    expect(failureWords(new PreviewFailure(404))).toMatch(/not found.*moved or deleted/)
    expect(failureWords(new PreviewFailure(401))).toMatch(/Sign in/)
    expect(failureWords(new PreviewFailure(409))).toMatch(/renumbered/)
    expect(failureWords(new PreviewFailure(-1))).toMatch(/too large/)
    expect(failureWords(new PreviewFailure(413))).toMatch(/too large/)
    expect(failureWords(new PreviewFailure(502))).toMatch(/mail server could not be reached/)
    expect(failureWords(new PreviewFailure(500))).toMatch(/went wrong on the server/)
    expect(failureWords(new PreviewFailure(0))).toMatch(/Can't reach the server/)
    expect(failureWords(new TypeError('Failed to fetch'))).toMatch(/Can't reach the server/)
    expect(failureWords(new PreviewFailure(418))).toMatch(/could not be loaded/)
  })
})

describe('fetching', () => {
  it('sends the session and no referrer, and fails with the status', async () => {
    const f = stub(new Response('x'))
    await fetchText('/a', 100)
    expect(f).toHaveBeenCalledWith('/a', expect.objectContaining({ credentials: 'same-origin', referrerPolicy: 'no-referrer' }))
    stub(new Response('no', { status: 404 }))
    await expect(fetchText('/a', 100)).rejects.toMatchObject({ status: 404 })
  })

  it('turns a network failure into status 0, and lets an abort through', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new TypeError('Failed to fetch'))))
    await expect(fetchBytes('/a', 100)).rejects.toMatchObject({ status: 0 })
    vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new DOMException('x', 'AbortError'))))
    await expect(fetchBytes('/a', 100)).rejects.toMatchObject({ name: 'AbortError' })
  })

  it('never hands the PDF host a truncated file', async () => {
    stub(() => new Response(new Uint8Array(50)))
    expect((await fetchBytes('/a', 100)).byteLength).toBe(50)
    stub(() => new Response(new Uint8Array(150)))
    await expect(fetchBytes('/a', 100)).rejects.toMatchObject({ status: -1 })
    stub(() => new Response('x', { headers: { 'Content-Length': '999999999' } }))
    await expect(fetchBytes('/a', 100)).rejects.toMatchObject({ status: -1 })
  })

  it('reads at most the cap of a text, and says when there is more', async () => {
    const r = await readCapped(new Response(bytesOf('abcdefghij')), 4)
    expect(new TextDecoder().decode(r.bytes)).toBe('abcd')
    expect(r.more).toBe(true)
    stub(() => new Response('hello'))
    expect(await fetchText('/a', 100)).toEqual({ text: 'hello', truncated: false })
    stub(() => new Response('hello world'))
    expect(await fetchText('/a', 5)).toEqual({ text: 'hello', truncated: true })
  })

  it('decodes UTF-8 and UTF-16, and replaces what is not text', () => {
    expect(decodeText(bytesOf('héllo €'))).toBe('héllo €')
    expect(decodeText(new Uint8Array([0xff, 0xfe, 0x68, 0x00, 0x69, 0x00]))).toBe('hi')
    expect(decodeText(new Uint8Array([0xfe, 0xff, 0x00, 0x68, 0x00, 0x69]))).toBe('hi')
    expect(decodeText(new Uint8Array([0x61, 0xff, 0x62]))).toBe('a\uFFFDb')
  })

  it('reads the extracted text leniently', async () => {
    expect(parseExtracted({ text: 'hi', source: 'ocr', lang: 'eng', note: 'n', truncated: true })).toEqual({ text: 'hi', source: 'ocr', lang: 'eng', note: 'n', truncated: true })
    expect(parseExtracted({ text: 5, note: null })).toEqual({ text: '', source: '', lang: '', note: '', truncated: false })
    expect(parseExtracted(null)).toEqual({ text: '', source: '', lang: '', note: '', truncated: false })
    stub(() => new Response(JSON.stringify({ text: 'body', note: '' }), { headers: { 'Content-Type': 'application/json' } }))
    expect((await fetchExtractedText('m', 0)).text).toBe('body')
    stub(() => new Response('<html>not json</html>'))
    await expect(fetchExtractedText('m', 0)).rejects.toBeInstanceOf(PreviewFailure)
    stub(() => new Response('{}', { status: 404 }))
    await expect(fetchExtractedText('m', 0)).rejects.toMatchObject({ status: 404 })
  })
})

describe('delimited text', () => {
  it('splits rows and cells, with quotes, doubled quotes and line breaks inside quotes', () => {
    const { rows } = parseDelimited('a,b,c\n1,"two, 2","say ""hi"""\r\n"line\nbreak",x,\n', ',', 100, 50)
    expect(rows).toEqual([['a', 'b', 'c'], ['1', 'two, 2', 'say "hi"'], ['line\nbreak', 'x', '']])
  })

  it('reads tabs, and keeps cells that start like formulas as plain text', () => {
    expect(parseDelimited('=1+1\t@SUM(A1)\n-2\t+3', '\t', 10, 10).rows).toEqual([['=1+1', '@SUM(A1)'], ['-2', '+3']])
  })

  it('stops at the row and column caps and says so', () => {
    const many = Array.from({ length: 700 }, (_, i) => `${i},x`).join('\n')
    const r = parseDelimited(many, ',', 500, 50)
    expect(r.rows).toHaveLength(500)
    expect(r.moreRows).toBe(true)
    const wide = parseDelimited(Array.from({ length: 80 }, (_, i) => i).join(','), ',', 10, 50)
    expect(wide.rows[0]).toHaveLength(50)
    expect(wide.moreCols).toBe(true)
    expect(parseDelimited('a\nb\n', ',', 2, 5)).toMatchObject({ moreRows: false })
    expect(parseDelimited('', ',', 5, 5).rows).toEqual([])
  })
})
