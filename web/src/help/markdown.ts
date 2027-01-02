// A small, safe Markdown reader for the guides in docs/help (docs/help is the one source: these files are also read on GitHub).
//
// It turns text into a tree of plain data, and the tree is drawn with Vue's own text nodes (HelpDoc.ts), so nothing here ever
// builds HTML and there is nothing to escape: raw HTML in a guide is shown as the text it is. Links are limited to three shapes
// (https://, a guide such as search.md, and #section); anything else, and every image, is shown as its text.
//
// Supported: headings, paragraphs, bullet and numbered lists (nested), block quotes, pipe tables, fenced code, horizontal rules,
// `code`, **bold**, *italic* and _italic_, [links](href). Nothing else: the guides are written for exactly this.

export type Inline =
  | { t: 'text'; v: string }
  | { t: 'code'; v: string }
  | { t: 'strong'; c: Inline[] }
  | { t: 'em'; c: Inline[] }
  | { t: 'link'; href: string; c: Inline[] }

export type Align = '' | 'left' | 'right' | 'center'

export type Block =
  | { t: 'heading'; level: number; id: string; c: Inline[] }
  | { t: 'para'; c: Inline[] }
  | { t: 'quote'; c: Block[] }
  | { t: 'list'; ordered: boolean; start: number; items: Block[][] }
  | { t: 'table'; head: Inline[][]; align: Align[]; rows: Inline[][][] }
  | { t: 'code'; lang: string; lines: string[] }
  | { t: 'rule' }

/** Where a link goes, once it has been judged safe. */
export type Target = { kind: 'external'; url: string } | { kind: 'page'; page: string; anchor: string } | { kind: 'anchor'; anchor: string }

const MAX_HREF = 2000

/** Judges a link. Only https://, http://, a guide (`search.md`, `search.md#section`) and `#section` are allowed; null for the rest. */
export function targetOf(href: string): Target | null {
  if (href.length === 0 || href.length > MAX_HREF || /[\u0000-\u0020\u007f"'<>\\`]/.test(href)) return null
  if (/^https?:\/\/[^/?#]+/i.test(href)) return { kind: 'external', url: href }
  const page = /^([a-z0-9-]+)\.md(?:#([A-Za-z0-9_-]+))?$/.exec(href)
  if (page) return { kind: 'page', page: page[1]!, anchor: page[2] ?? '' }
  const anchor = /^#([A-Za-z0-9_-]+)$/.exec(href)
  if (anchor) return { kind: 'anchor', anchor: anchor[1]! }
  return null
}

const PUNCT = /[!-/:-@[-`{-~]/

// ---- inline ----

/** Reads the inline parts of one paragraph, cell or heading. */
export function parseInline(src: string): Inline[] {
  const out: Inline[] = []
  let buf = ''
  const flush = () => {
    if (buf) {
      out.push({ t: 'text', v: buf })
      buf = ''
    }
  }
  let i = 0
  while (i < src.length) {
    const c = src[i]!
    if (c === '\\' && i + 1 < src.length && PUNCT.test(src[i + 1]!)) {
      buf += src[i + 1]
      i += 2
      continue
    }
    if (c === '`') {
      let n = 1
      while (src[i + n] === '`') n++
      const fence = '`'.repeat(n)
      const end = findRun(src, fence, i + n)
      if (end >= 0) {
        let code = src.slice(i + n, end)
        if (code.length > 2 && code.startsWith(' ') && code.endsWith(' ') && code.trim() !== '') code = code.slice(1, -1)
        flush()
        out.push({ t: 'code', v: code })
        i = end + n
        continue
      }
      buf += fence
      i += n
      continue
    }
    if (c === '!' && src[i + 1] === '[') {
      // An image is never fetched: its description is shown as text.
      const link = readLink(src, i + 1)
      if (link) {
        buf += plain(parseInline(link.text))
        i = link.end
        continue
      }
    }
    if (c === '[') {
      const link = readLink(src, i)
      if (link) {
        const inner = parseInline(link.text)
        if (targetOf(link.href)) {
          flush()
          out.push({ t: 'link', href: link.href, c: inner })
        } else {
          // A link that is not allowed is just its words.
          flush()
          out.push(...inner)
        }
        i = link.end
        continue
      }
    }
    if ((c === '*' || c === '_') && canOpen(src, i)) {
      const strong = src[i + 1] === c && src[i + 2] !== ' '
      const mark = strong ? c + c : c
      const end = findEmphasisEnd(src, i + mark.length, mark)
      if (end > i + mark.length) {
        flush()
        const inner = parseInline(src.slice(i + mark.length, end))
        out.push(strong ? { t: 'strong', c: inner } : { t: 'em', c: inner })
        i = end + mark.length
        continue
      }
    }
    buf += c
    i++
  }
  flush()
  return out
}

/** The index of the next run of exactly this many backticks. */
function findRun(src: string, fence: string, from: number): number {
  let i = from
  while (i < src.length) {
    const at = src.indexOf(fence, i)
    if (at < 0) return -1
    let end = at + fence.length
    while (src[end] === '`') end++
    if (end - at === fence.length) return at
    i = end
  }
  return -1
}

/** Reads [text](href) starting at the bracket. */
function readLink(src: string, at: number): { text: string; href: string; end: number } | null {
  let depth = 0
  let i = at
  for (; i < src.length; i++) {
    const c = src[i]!
    if (c === '\\') i++
    else if (c === '`') {
      const end = findRun(src, '`', i + 1)
      if (end > 0) i = end
    } else if (c === '[') depth++
    else if (c === ']') {
      depth--
      if (depth === 0) break
    }
  }
  if (i >= src.length || src[i + 1] !== '(') return null
  // The address ends at the bracket that closes the opening one, so (a) inside it is part of it.
  let close = i + 2
  for (let open = 1; close < src.length; close++) {
    if (src[close] === '(') open++
    else if (src[close] === ')' && --open === 0) break
  }
  if (close >= src.length) return null
  return { text: src.slice(at + 1, i), href: src.slice(i + 2, close).trim(), end: close + 1 }
}

/** An emphasis mark opens before a word, not before a space; an underscore only at the start of a word (snake_case stays as it is). */
function canOpen(src: string, i: number): boolean {
  const c = src[i]!
  const next = src[i + 1]
  if (next === undefined || next === ' ') return false
  if (c === '_') {
    const prev = src[i - 1]
    if (prev !== undefined && /[A-Za-z0-9]/.test(prev)) return false
  }
  return true
}

function findEmphasisEnd(src: string, from: number, mark: string): number {
  let i = from
  while (i < src.length) {
    const c = src[i]!
    if (c === '\\') {
      i += 2
      continue
    }
    if (c === '`') {
      let n = 1
      while (src[i + n] === '`') n++
      const end = findRun(src, '`'.repeat(n), i + n)
      i = end >= 0 ? end + n : i + n
      continue
    }
    if (src.startsWith(mark, i) && src[i - 1] !== ' ' && i > from) {
      if (mark === '_' && /[A-Za-z0-9]/.test(src[i + 1] ?? '')) {
        i++
        continue
      }
      return i
    }
    i++
  }
  return -1
}

/** The words of some inline parts, without marks. */
export function plain(parts: readonly Inline[]): string {
  return parts.map((p) => (p.t === 'text' || p.t === 'code' ? p.v : plain(p.c))).join('')
}

// ---- blocks ----

/** The address of a heading within its page: lower case, letters and digits, dashes for spaces (as GitHub makes them). */
export function slug(text: string): string {
  return text
    .toLowerCase()
    .replace(/[^\p{L}\p{N} _-]/gu, '')
    .trim()
    .replace(/ /g, '-')
}

const FENCE = /^ {0,3}(`{3,})\s*([A-Za-z0-9_-]*)[^`]*$/
const HEADING = /^ {0,3}(#{1,6})[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/
const RULE = /^ {0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/
const ITEM = /^( {0,3})([-*+]|\d{1,9}[.)])( +|$)(.*)$/
const SEPARATOR = /^\s*\|?\s*:?-{1,}:?\s*(\|\s*:?-{1,}:?\s*)*\|?\s*$/

/** Reads a whole guide. */
export function parseMarkdown(src: string): Block[] {
  const lines = src.replace(/\r\n?/g, '\n').split('\n')
  const seen = new Map<string, number>()
  return blocks(lines, seen)
}

function blocks(lines: string[], seen: Map<string, number>): Block[] {
  const out: Block[] = []
  let i = 0
  while (i < lines.length) {
    const line = lines[i]!
    if (line.trim() === '') {
      i++
      continue
    }
    const fence = FENCE.exec(line)
    if (fence) {
      const ticks = fence[1]!.length
      const body: string[] = []
      i++
      while (i < lines.length && !new RegExp('^ {0,3}`{' + ticks + ',}\\s*$').test(lines[i]!)) body.push(lines[i++]!)
      i++ // the closing fence (a block left open runs to the end)
      out.push({ t: 'code', lang: fence[2]!.toLowerCase(), lines: body })
      continue
    }
    const heading = HEADING.exec(line)
    if (heading) {
      const c = parseInline(heading[2]!.trim())
      const base = slug(plain(c)) || 'section'
      const n = seen.get(base) ?? 0
      seen.set(base, n + 1)
      out.push({ t: 'heading', level: heading[1]!.length, id: n ? `${base}-${n}` : base, c })
      i++
      continue
    }
    if (RULE.test(line)) {
      out.push({ t: 'rule' })
      i++
      continue
    }
    if (/^ {0,3}>/.test(line)) {
      const inner: string[] = []
      while (i < lines.length && /^ {0,3}>/.test(lines[i]!)) inner.push(lines[i++]!.replace(/^ {0,3}> ?/, ''))
      out.push({ t: 'quote', c: blocks(inner, seen) })
      continue
    }
    if (ITEM.test(line) && !RULE.test(line)) {
      const [block, next] = list(lines, i, seen)
      out.push(block)
      i = next
      continue
    }
    if (line.includes('|') && i + 1 < lines.length && SEPARATOR.test(lines[i + 1]!) && lines[i + 1]!.includes('-')) {
      const head = cells(line)
      const sep = cells(lines[i + 1]!)
      if (head.length === sep.length) {
        const align = sep.map((s): Align => (s.startsWith(':') && s.endsWith(':') ? 'center' : s.endsWith(':') ? 'right' : s.startsWith(':') ? 'left' : ''))
        const rows: Inline[][][] = []
        i += 2
        while (i < lines.length && lines[i]!.trim() !== '' && lines[i]!.includes('|')) {
          const row = cells(lines[i++]!)
          while (row.length < head.length) row.push('')
          rows.push(row.slice(0, head.length).map(parseInline))
        }
        out.push({ t: 'table', head: head.map(parseInline), align, rows })
        continue
      }
    }
    // A paragraph runs until a blank line or the start of another block.
    const para: string[] = [line.trim()]
    i++
    while (i < lines.length && lines[i]!.trim() !== '' && !startsBlock(lines[i]!)) para.push(lines[i++]!.trim())
    out.push({ t: 'para', c: parseInline(para.join(' ')) })
  }
  return out
}

function startsBlock(line: string): boolean {
  return FENCE.test(line) || HEADING.test(line) || /^ {0,3}>/.test(line) || (ITEM.test(line) && !RULE.test(line)) || RULE.test(line)
}

/** Splits a table row into cells at the pipes that are not escaped. */
function cells(line: string): string[] {
  let s = line.trim()
  if (s.startsWith('|')) s = s.slice(1)
  const out: string[] = []
  let cur = ''
  for (let i = 0; i < s.length; i++) {
    const c = s[i]!
    if (c === '\\' && s[i + 1] === '|') {
      cur += '|'
      i++
    } else if (c === '|') {
      out.push(cur.trim())
      cur = ''
    } else cur += c
  }
  if (cur.trim() !== '' || out.length === 0 || !s.endsWith('|')) out.push(cur.trim())
  return out
}

function list(lines: string[], from: number, seen: Map<string, number>): [Block, number] {
  const first = ITEM.exec(lines[from]!)!
  const ordered = /\d/.test(first[2]!)
  const start = ordered ? parseInt(first[2]!, 10) : 1
  const items: Block[][] = []
  let i = from
  while (i < lines.length) {
    const m = ITEM.exec(lines[i]!)
    if (!m || RULE.test(lines[i]!) || /\d/.test(m[2]!) !== ordered) break
    // The item's text starts after its marker; continuation lines are indented at least that far.
    const width = m[1]!.length + m[2]!.length + Math.max(1, Math.min(m[3]!.length, 4))
    const body: string[] = [m[4] ?? '']
    i++
    while (i < lines.length) {
      const l = lines[i]!
      if (l.trim() === '') {
        // A blank line stays in the item when what follows is indented under it.
        let j = i
        while (j < lines.length && lines[j]!.trim() === '') j++
        if (j < lines.length && indentOf(lines[j]!) >= width) {
          for (; i < j; i++) body.push('')
          continue
        }
        break
      }
      if (indentOf(l) >= width) body.push(l.slice(width))
      else if (!startsBlock(l) && body[body.length - 1]!.trim() !== '') body.push(l.trim()) // a wrapped line of the same paragraph
      else break
      i++
    }
    items.push(blocks(body, seen))
    while (i < lines.length && lines[i]!.trim() === '' && i + 1 < lines.length && ITEM.test(lines[i + 1]!)) i++
  }
  return [{ t: 'list', ordered, start, items }, i]
}

function indentOf(line: string): number {
  let n = 0
  while (n < line.length && line[n] === ' ') n++
  return n
}

// ---- text of a guide, for the filter ----

/** Every word of some blocks, as one lower case string, for finding a page that mentions something. */
export function textOf(blocks: readonly Block[]): string {
  const parts: string[] = []
  const walk = (b: Block) => {
    switch (b.t) {
      case 'heading':
      case 'para':
        parts.push(plain(b.c))
        break
      case 'quote':
        b.c.forEach(walk)
        break
      case 'list':
        b.items.forEach((item) => item.forEach(walk))
        break
      case 'table':
        parts.push(...b.head.map(plain), ...b.rows.flatMap((r) => r.map(plain)))
        break
      case 'code':
        parts.push(b.lines.join(' '))
        break
    }
  }
  blocks.forEach(walk)
  return parts.join(' ').replace(/\s+/g, ' ')
}
