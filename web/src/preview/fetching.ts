// Reading an attachment for the preview. It is fetched with the session cookie like any API call (a fetch, never a
// navigation, so the download protections of the endpoint stay as they are: Content-Disposition: attachment, a CSP of
// `sandbox; default-src 'none'`, nosniff), and what comes back is bytes for the PDF host, or text shown as text.

/** The address of one attachment of one message (the reader's own endpoint). */
export const attachmentUrl = (messageId: string, index: number): string => `/api/v1/messages/${encodeURIComponent(messageId)}/attachments/${index}`
/** The text that was read from an attachment: its text layer, its words, or what OCR saw. */
export const attachmentTextUrl = (messageId: string, index: number): string => `${attachmentUrl(messageId, index)}/text`

export class PreviewFailure extends Error {
  constructor(
    /** An HTTP status, or 0 for the network, or -1 when the file is over the cap. */
    readonly status: number,
  ) {
    super(`preview failed (${status})`)
  }
}

/** What went wrong, in words, with what to do about it. */
export function failureWords(e: unknown): string {
  const status = e instanceof PreviewFailure ? e.status : 0
  switch (status) {
    case 401: return 'Your session ended. Sign in again to see this file.'
    case 403: return 'You are not allowed to see this file.'
    case 404: return 'This file was not found. The message may have been moved or deleted on the mail server. Reload the message.'
    case 409: return 'The folder was renumbered on the mail server, so this file cannot be found. Reload the folder.'
    case 413:
    case -1: return 'This file is too large to show here. Download it instead.'
    case 429: return 'Too many requests. Wait a moment and try again.'
    case 502:
    case 503:
    case 504: return 'The mail server could not be reached. Try again in a moment.'
    case 0: return "Can't reach the server. Check your connection and try again."
    default: return status >= 500 ? 'Something went wrong on the server. Try again.' : 'This file could not be loaded.'
  }
}

/** Reads a response body up to `max` bytes. Returns what it got, and whether there was more. */
export async function readCapped(res: Response, max: number): Promise<{ bytes: Uint8Array; more: boolean }> {
  const reader = res.body?.getReader()
  if (!reader) {
    const all = new Uint8Array(await res.arrayBuffer())
    return { bytes: all.subarray(0, max), more: all.length > max }
  }
  const chunks: Uint8Array[] = []
  let total = 0
  let more = false
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    if (total + value.length > max) {
      chunks.push(value.subarray(0, max - total))
      total = max
      more = true
      await reader.cancel()
      break
    }
    chunks.push(value)
    total += value.length
  }
  const bytes = new Uint8Array(total)
  let at = 0
  for (const c of chunks) {
    bytes.set(c, at)
    at += c.length
  }
  return { bytes, more }
}

async function get(url: string, signal?: AbortSignal): Promise<Response> {
  let res: Response
  try {
    res = await fetch(url, { signal, credentials: 'same-origin', referrerPolicy: 'no-referrer' })
  } catch (e) {
    if ((e as { name?: string }).name === 'AbortError') throw e
    throw new PreviewFailure(0)
  }
  if (!res.ok) throw new PreviewFailure(res.status)
  return res
}

/** The bytes of a file, for the PDF host. More than `max` is a failure, never a truncated PDF. */
export async function fetchBytes(url: string, max: number, signal?: AbortSignal): Promise<ArrayBuffer> {
  const res = await get(url, signal)
  const declared = Number(res.headers.get('Content-Length'))
  if (Number.isFinite(declared) && declared > max) throw new PreviewFailure(-1)
  const { bytes, more } = await readCapped(res, max)
  if (more) throw new PreviewFailure(-1)
  // A copy that owns exactly its bytes, so that the whole buffer can be transferred.
  return bytes.slice().buffer
}

/** Decodes bytes as text: UTF-16 when it says so, UTF-8 otherwise, and what is not valid becomes U+FFFD. */
export function decodeText(bytes: Uint8Array): string {
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xfe) return new TextDecoder('utf-16le').decode(bytes.subarray(2))
  if (bytes.length >= 2 && bytes[0] === 0xfe && bytes[1] === 0xff) return new TextDecoder('utf-16be').decode(bytes.subarray(2))
  return new TextDecoder('utf-8').decode(bytes)
}

/** The first `max` bytes of a file as text. */
export async function fetchText(url: string, max: number, signal?: AbortSignal): Promise<{ text: string; truncated: boolean }> {
  const res = await get(url, signal)
  const { bytes, more } = await readCapped(res, max)
  return { text: decodeText(bytes), truncated: more }
}

/** What the server read out of an attachment. `note` says why there is no text, when there is none. */
export interface ExtractedText {
  text: string
  /** "extract" (the file's own text) or "ocr" (read from a picture), when the server says. */
  source: string
  lang: string
  note: string
  truncated: boolean
}

const str = (v: unknown): string => (typeof v === 'string' ? v : '')

/** Reads the answer of the text endpoint, leniently: a missing field is empty, a wrong type is ignored. */
export function parseExtracted(body: unknown): ExtractedText {
  const o = typeof body === 'object' && body !== null ? (body as Record<string, unknown>) : {}
  return { text: str(o.text), source: str(o.source), lang: str(o.lang), note: str(o.note), truncated: o.truncated === true }
}

export async function fetchExtractedText(messageId: string, index: number, signal?: AbortSignal): Promise<ExtractedText> {
  const res = await get(attachmentTextUrl(messageId, index), signal)
  try {
    return parseExtracted(await res.json())
  } catch {
    throw new PreviewFailure(502)
  }
}

/** Splits delimited text into rows of cells: quotes, doubled quotes and line breaks inside quotes are understood. Capped. */
export function parseDelimited(text: string, delimiter: ',' | '\t', maxRows: number, maxCols: number): { rows: string[][]; moreRows: boolean; moreCols: boolean } {
  const rows: string[][] = []
  let row: string[] = []
  let cell = ''
  let quoted = false
  let moreCols = false
  let moreRows = false
  const endCell = () => {
    if (row.length < maxCols) row.push(cell)
    else moreCols = true
    cell = ''
  }
  const endRow = () => {
    endCell()
    rows.push(row)
    row = []
  }
  for (let i = 0; i < text.length; i++) {
    const c = text[i]!
    if (quoted) {
      if (c === '"') {
        if (text[i + 1] === '"') {
          cell += '"'
          i++
        } else quoted = false
      } else cell += c
      continue
    }
    if (c === '"' && cell === '') quoted = true
    else if (c === delimiter) endCell()
    else if (c === '\n' || c === '\r') {
      if (c === '\r' && text[i + 1] === '\n') i++
      endRow()
      if (rows.length >= maxRows) {
        moreRows = i < text.length - 1 && text.slice(i + 1).trim() !== ''
        return { rows, moreRows, moreCols }
      }
    } else cell += c
  }
  if (cell !== '' || row.length > 0) endRow()
  return { rows, moreRows, moreCols }
}
