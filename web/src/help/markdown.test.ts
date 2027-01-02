import { describe, expect, it } from 'vitest'
import { parseInline, parseMarkdown, plain, slug, targetOf, textOf, type Block, type Inline } from './markdown'

const inline = (s: string) => parseInline(s)
const flat = (parts: Inline[]): Inline[] => parts.flatMap((p) => (p.t === 'strong' || p.t === 'em' || p.t === 'link' ? [p, ...flat(p.c)] : [p]))
const kinds = (s: string) => flat(inline(s)).map((p) => p.t)

describe('inline text', () => {
  it('reads code, bold and italic', () => {
    expect(inline('a `b*c` d')).toEqual([{ t: 'text', v: 'a ' }, { t: 'code', v: 'b*c' }, { t: 'text', v: ' d' }])
    expect(inline('**bold** and *soft* and _also soft_')).toEqual([
      { t: 'strong', c: [{ t: 'text', v: 'bold' }] },
      { t: 'text', v: ' and ' },
      { t: 'em', c: [{ t: 'text', v: 'soft' }] },
      { t: 'text', v: ' and ' },
      { t: 'em', c: [{ t: 'text', v: 'also soft' }] },
    ])
  })

  it('leaves stars, underscores and lone marks alone when they do not open anything', () => {
    expect(plain(inline('2 * 3 * 4 and snake_case_name and a*b'))).toBe('2 * 3 * 4 and snake_case_name and a*b')
    expect(plain(inline('an unclosed *star'))).toBe('an unclosed *star')
    expect(plain(inline('an unclosed `tick'))).toBe('an unclosed `tick')
  })

  it('keeps marks inside code as they are', () => {
    expect(inline('`**not bold**` and ``a ` b``')).toEqual([{ t: 'code', v: '**not bold**' }, { t: 'text', v: ' and ' }, { t: 'code', v: 'a ` b' }])
  })

  it('reads escapes', () => {
    expect(plain(inline('\\*not emphasis\\* and \\[not a link\\](x)'))).toBe('*not emphasis* and [not a link](x)')
  })

  it('reads links to the web, to a guide and to a section', () => {
    expect(inline('[site](https://example.org/a?b=1#c)')).toEqual([{ t: 'link', href: 'https://example.org/a?b=1#c', c: [{ t: 'text', v: 'site' }] }])
    expect(kinds('[Search](search.md) [part](search.md#recipes) [here](#top)')).toEqual(['link', 'text', 'text', 'link', 'text', 'text', 'link', 'text'])
    expect(targetOf('search.md#what-is-refused')).toEqual({ kind: 'page', page: 'search', anchor: 'what-is-refused' })
    expect(targetOf('#x')).toEqual({ kind: 'anchor', anchor: 'x' })
    expect(targetOf('http://example.org')).toEqual({ kind: 'external', url: 'http://example.org' })
  })
})

describe('hostile input', () => {
  const hostileLinks = [
    'javascript:alert(1)',
    'JaVaScRiPt:alert(1)',
    ' javascript:alert(1)',
    'data:text/html;base64,PHNjcmlwdD4=',
    'vbscript:msgbox(1)',
    'file:///etc/passwd',
    '//evil.example/x',
    '/relative/path',
    '../secret.md',
    'http://',
    'https://a b.example',
    'https://ex.example/"onmouseover="alert(1)',
    'mailto:a@b.example',
    'search.md/../x',
    '#a b',
    'java\tscript:alert(1)',
    'https://x.example/\u0000',
  ]
  it.each(hostileLinks)('does not make a link of %j', (href) => {
    const parts = inline(`[click me](${href})`)
    expect(flat(parts).some((p) => p.t === 'link')).toBe(false)
    expect(plain(parts)).toContain('click me')
  })

  it('never makes an image: its description is shown as text', () => {
    const parts = inline('![a picture](https://example.org/x.png) and ![x](javascript:alert(1))')
    expect(flat(parts).some((p) => p.t === 'link')).toBe(false)
    expect(plain(parts)).toBe('a picture and x')
  })

  it('shows raw HTML as the text it is, for the page to escape', () => {
    const blocks = parseMarkdown('<script>alert(1)</script>\n\n<img src=x onerror=alert(1)> and <b>bold</b>\n\n<iframe src="https://evil.example"></iframe>')
    expect(blocks.map((b) => b.t)).toEqual(['para', 'para', 'para'])
    expect(textOf(blocks)).toContain('<script>alert(1)</script>')
    expect(textOf(blocks)).toContain('<img src=x onerror=alert(1)>')
  })

  it('keeps HTML inside code and tables as text too', () => {
    const blocks = parseMarkdown('| a | b |\n|---|---|\n| <script>x</script> | `<img onerror=1>` |\n\n```\n<script>y</script>\n```')
    expect(blocks[0]!.t).toBe('table')
    expect(blocks[1]).toEqual({ t: 'code', lang: '', lines: ['<script>y</script>'] })
  })

  it('does not follow a heading that pretends to be an address or a class', () => {
    const [h] = parseMarkdown('## "><script>alert(1)</script> Title')
    expect(h).toMatchObject({ t: 'heading', level: 2 })
    expect((h as Extract<Block, { t: 'heading' }>).id).toMatch(/^[\p{L}\p{N}_-]+$/u)
  })

  it('takes only a plain word as the language of a code block', () => {
    const [b] = parseMarkdown('```query" onmouseover="x\nfoo\n```')
    expect(b).toMatchObject({ t: 'code', lang: 'query' })
  })

  it('survives deep nesting and long runs of marks without hanging', () => {
    const start = Date.now()
    parseMarkdown('> '.repeat(500) + 'x')
    parseMarkdown('*'.repeat(5000))
    parseMarkdown('['.repeat(3000) + '](' + '('.repeat(3000))
    parseMarkdown('`'.repeat(4000))
    parseMarkdown('- '.repeat(400) + 'x')
    expect(Date.now() - start).toBeLessThan(3000)
  })

  it('reads an unclosed code block to the end without losing the page', () => {
    const blocks = parseMarkdown('```text\nnever closed\nmore')
    expect(blocks).toEqual([{ t: 'code', lang: 'text', lines: ['never closed', 'more'] }])
  })
})

describe('blocks', () => {
  it('reads headings with addresses that are unique within the page', () => {
    const blocks = parseMarkdown('# One\n\n## Same\n\ntext\n\n## Same\n\n### Café, and more!')
    expect(blocks.filter((b) => b.t === 'heading').map((b) => (b as Extract<Block, { t: 'heading' }>).id)).toEqual(['one', 'same', 'same-1', 'café-and-more'])
    expect(slug('What is refused, and what to use instead')).toBe('what-is-refused-and-what-to-use-instead')
  })

  it('reads paragraphs that wrap over lines', () => {
    const blocks = parseMarkdown('first line\nsecond line\n\nnext paragraph')
    expect(blocks).toHaveLength(2)
    expect(plain((blocks[0] as Extract<Block, { t: 'para' }>).c)).toBe('first line second line')
  })

  it('reads bullet lists, numbered lists and nested lists', () => {
    const blocks = parseMarkdown('- a\n- b\n  - b1\n  - b2\n- c\n\n1. one\n2. two\n   with more\n3. three')
    const [bullets, numbers] = blocks as Extract<Block, { t: 'list' }>[]
    expect(bullets!.ordered).toBe(false)
    expect(bullets!.items).toHaveLength(3)
    expect(bullets!.items[1]!.map((b) => b.t)).toEqual(['para', 'list'])
    expect(numbers!.ordered).toBe(true)
    expect(numbers!.items).toHaveLength(3)
    expect(plain((numbers!.items[1]![0] as Extract<Block, { t: 'para' }>).c)).toBe('two with more')
  })

  it('keeps a table and a code block inside a list item', () => {
    const blocks = parseMarkdown('1. Tick:\n\n   | A | B |\n   |---|---|\n   | 1 | 2 |\n\n2. Then:\n\n   ```bash\n   run it\n   ```\n3. Done')
    const list = blocks[0] as Extract<Block, { t: 'list' }>
    expect(list.items).toHaveLength(3)
    expect(list.items[0]!.map((b) => b.t)).toEqual(['para', 'table'])
    expect(list.items[1]![1]).toEqual({ t: 'code', lang: 'bash', lines: ['run it'] })
  })

  it('reads tables with alignment, escaped pipes and short rows', () => {
    const [t] = parseMarkdown('| Left | Mid | Right |\n|:---|:---:|---:|\n| a \\| b | `c` | d |\n| only one |') as Extract<Block, { t: 'table' }>[]
    expect(t!.align).toEqual(['left', 'center', 'right'])
    expect(t!.head.map(plain)).toEqual(['Left', 'Mid', 'Right'])
    expect(plain(t!.rows[0]![0]!)).toBe('a | b')
    expect(t!.rows[1]!.map(plain)).toEqual(['only one', '', ''])
  })

  it('reads block quotes and rules', () => {
    const blocks = parseMarkdown('> a summary\n> second line\n\n---\n\ntext')
    expect(blocks.map((b) => b.t)).toEqual(['quote', 'rule', 'para'])
    expect(textOf(blocks)).toContain('a summary second line')
  })

  it('does not take a dash rule for a list', () => {
    expect(parseMarkdown('---').map((b) => b.t)).toEqual(['rule'])
    expect(parseMarkdown('- - -').map((b) => b.t)).toEqual(['rule'])
    expect(parseMarkdown('-not a list').map((b) => b.t)).toEqual(['para'])
  })

  it('takes a fence of four ticks as one that may hold three', () => {
    const blocks = parseMarkdown('````text\n```\nnested\n```\n````')
    expect(blocks).toEqual([{ t: 'code', lang: 'text', lines: ['```', 'nested', '```'] }])
  })

  it('returns nothing for nothing', () => {
    expect(parseMarkdown('')).toEqual([])
    expect(parseMarkdown('\n\n  \n')).toEqual([])
  })
})
