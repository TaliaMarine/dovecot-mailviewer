import { describe, expect, it } from 'vitest'
import { plain, targetOf, type Block, type Inline } from './markdown'
import { filterPages, makePage, makePages, ORDER, pages, SEARCH_ERRORS_ANCHOR, wordsOf, type HelpPage } from './pages'

// These read the real guides of docs/help, as the app builds them in.

const linksOf = (blocks: readonly Block[]): string[] => {
  const out: string[] = []
  const inline = (parts: readonly Inline[]) => {
    for (const p of parts) {
      if (p.t === 'link') {
        out.push(p.href)
        inline(p.c)
      } else if (p.t === 'strong' || p.t === 'em') inline(p.c)
    }
  }
  const walk = (b: Block) => {
    if (b.t === 'heading' || b.t === 'para') inline(b.c)
    else if (b.t === 'quote') b.c.forEach(walk)
    else if (b.t === 'list') b.items.forEach((i) => i.forEach(walk))
    else if (b.t === 'table') [...b.head, ...b.rows.flat()].forEach(inline)
  }
  blocks.forEach(walk)
  return out
}
const headingIds = (p: HelpPage): string[] => {
  const ids: string[] = []
  const walk = (b: Block) => {
    if (b.t === 'heading') ids.push(b.id)
    else if (b.t === 'quote') b.c.forEach(walk)
    else if (b.t === 'list') b.items.forEach((i) => i.forEach(walk))
  }
  p.blocks.forEach(walk)
  return ids
}

describe('the guides of docs/help', () => {
  it('are all there, in the order of the index, each with a title and a summary', () => {
    expect(pages.map((p) => p.id)).toEqual(ORDER)
    for (const p of pages) {
      expect(p.title, p.id).not.toBe(p.id)
      expect(p.summary.length, p.id).toBeGreaterThan(20)
      expect(p.blocks.length, p.id).toBeGreaterThan(5)
    }
  })

  it('read every table whole: a table that did not parse would be left as a paragraph of pipes', () => {
    for (const p of pages) {
      const walk = (b: Block) => {
        if (b.t === 'para') expect(plain(b.c), `${p.id}: ${plain(b.c).slice(0, 60)}`).not.toMatch(/^\|.*\|\s*$|\|---/)
        if (b.t === 'table') for (const r of b.rows) expect(r.length, p.id).toBe(b.head.length)
        if (b.t === 'quote') b.c.forEach(walk)
        if (b.t === 'list') b.items.forEach((i) => i.forEach(walk))
      }
      p.blocks.forEach(walk)
    }
  })

  it('link only to places that exist: another guide, a section of one, or a section of the same guide', () => {
    for (const p of pages) {
      for (const href of linksOf(p.blocks)) {
        const to = targetOf(href)
        expect(to, `${p.id}: ${href}`).not.toBeNull()
        if (to?.kind === 'page') {
          const other = pages.find((x) => x.id === to.page)
          expect(other, `${p.id}: ${href}`).toBeDefined()
          if (to.anchor) expect(headingIds(other!), `${p.id}: ${href}`).toContain(to.anchor)
        }
        if (to?.kind === 'anchor') expect(headingIds(p), `${p.id}: ${href}`).toContain(to.anchor)
      }
    }
  })

  it('have the section that "Search help" and the keyboard list open', () => {
    expect(headingIds(pages.find((p) => p.id === 'search')!)).toContain(SEARCH_ERRORS_ANCHOR)
    expect(headingIds(pages.find((p) => p.id === 'palette-and-keys')!)).toContain('keyboard-shortcuts')
  })

  it('carry many examples that can be tried', () => {
    let queries = 0
    for (const p of pages) {
      const walk = (b: Block) => {
        if (b.t === 'code' && b.lang === 'query') queries += b.lines.filter((l) => l.trim()).length
        if (b.t === 'list') b.items.forEach((i) => i.forEach(walk))
      }
      p.blocks.forEach(walk)
    }
    expect(queries).toBeGreaterThan(100)
  })

  it('explain the ready-made prompt of the AI guide as text blocks, which can be copied', () => {
    const ai = pages.find((p) => p.id === 'ai-agents')!
    const texts = ai.blocks.filter((b): b is Extract<Block, { t: 'code' }> => b.t === 'code' && b.lang === 'text')
    expect(texts.length).toBeGreaterThanOrEqual(4)
    expect(texts[0]!.lines.join('\n')).toContain('dry_run')
  })
})

describe('the filter', () => {
  const small = makePages({
    '/x/alpha.md': '# Alpha\n\n> The first page.\n\n## Part\n\nMentions Invoices and the archive.\n',
    '/x/beta.md': '# Beta about invoices\n\n> The second page.\n\n## Part\n\nSomething else, and a café.\n',
    '/x/gamma.md': '# Gamma\n\n> The third.\n\n```query\nfrom:acme has:attachment\n```\n',
  })

  it('reads a guide into its title, summary and body', () => {
    const p = makePage('alpha', '# Alpha\n\n> A summary, **bold**.\n\n## Part\n\ntext')
    expect(p.title).toBe('Alpha')
    expect(p.summary).toBe('A summary, bold.')
    expect(p.blocks.map((b) => b.t)).toEqual(['heading', 'para'])
  })

  it('puts the guides of the index first and the others after, by title', () => {
    const made = makePages({ '/x/zeta.md': '# Zeta\n\n> z\n', '/x/search.md': '# Search\n\n> s\n', '/x/apple.md': '# Apple\n\n> a\n' })
    expect(made.map((p) => p.id)).toEqual(['search', 'apple', 'zeta'])
  })

  it('finds pages in any case, with the title matches first', () => {
    const m = filterPages(small, 'INVOICES')
    expect(m.map((x) => x.page.id)).toEqual(['beta', 'alpha'])
    expect(m[1]!.snippet.toLowerCase()).toContain('invoices')
  })

  it('needs every word, anywhere on the page', () => {
    expect(filterPages(small, 'invoices archive').map((x) => x.page.id)).toEqual(['alpha'])
    expect(filterPages(small, 'invoices unicorn')).toEqual([])
  })

  it('looks in examples too', () => {
    expect(filterPages(small, 'has:attachment').map((x) => x.page.id)).toEqual(['gamma'])
  })

  it('lists every page for nothing', () => {
    expect(filterPages(small, '   ').map((x) => x.page.id)).toEqual(['alpha', 'beta', 'gamma'])
    expect(wordsOf('  Two  WORDS ')).toEqual(['two', 'words'])
  })

  it('finds the real guides by what they say', () => {
    expect(filterPages(pages, 'undo_batch').map((x) => x.page.id)).toContain('ai-agents')
    expect(filterPages(pages, 'hierarchical').map((x) => x.page.id)).toContain('organizing')
    expect(filterPages(pages, 'keyboard')[0]!.page.id).toBe('palette-and-keys')
  })
})
