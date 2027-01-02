import { parseMarkdown, plain, textOf, type Block } from './markdown'

// The guides are the Markdown files of docs/help, read at build time: the same text is on GitHub and in the app, so the two cannot
// drift apart. (The build needs docs/help next to web/: see deploy/Dockerfile.)
const sources = import.meta.glob<string>('../../../docs/help/*.md', { query: '?raw', import: 'default', eager: true })

export interface HelpPage {
  /** The file name without .md: what `?help=` takes and what links between guides name. */
  id: string
  title: string
  summary: string
  /** The body, after the title and the summary. */
  blocks: Block[]
  /** Everything a person could look for, in lower case. */
  haystack: string
}

/** The section of the search guide that explains what the messages under the search box mean: "Search help" opens it. */
export const SEARCH_ERRORS_ANCHOR = 'what-is-refused-and-what-to-use-instead'

/** The order of the index. A guide not listed here comes after these, by title. */
export const ORDER = [
  'getting-started',
  'search',
  'filters-and-facets',
  'organizing',
  'people-and-attachments',
  'files',
  'exports',
  'palette-and-keys',
  'ai-agents',
  'privacy-and-safety',
  'troubleshooting',
]

/** Makes the page of one guide: its title is the first `# Title`, its summary the quotation after it. */
export function makePage(id: string, source: string): HelpPage {
  const all = parseMarkdown(source)
  let title = id
  let summary = ''
  let at = 0
  const first = all[0]
  if (first?.t === 'heading' && first.level === 1) {
    title = plain(first.c)
    at = 1
    const next = all[1]
    if (next?.t === 'quote') {
      summary = textOf(next.c)
      at = 2
    }
  }
  const blocks = all.slice(at)
  return { id, title, summary, blocks, haystack: `${title} ${summary} ${textOf(blocks)}`.toLowerCase() }
}

/** Makes the pages of some guides, given as a table from file path to text, in the order of the index. */
export function makePages(files: Record<string, string>): HelpPage[] {
  const pages = Object.entries(files).map(([path, text]) => makePage(path.replace(/^.*\//, '').replace(/\.md$/, ''), text))
  const rank = (p: HelpPage) => (ORDER.includes(p.id) ? ORDER.indexOf(p.id) : ORDER.length)
  return pages.sort((a, b) => rank(a) - rank(b) || a.title.localeCompare(b.title, 'en'))
}

export const pages: HelpPage[] = makePages(sources)

export const pageById = (id: string | null | undefined, from: readonly HelpPage[] = pages): HelpPage | undefined => from.find((p) => p.id === id)

export interface Match {
  page: HelpPage
  /** A few words around the first place the page mentions what was asked for. */
  snippet: string
}

/** The words of a filter, as typed: lower case, without empty ones. */
export const wordsOf = (q: string): string[] => q.toLowerCase().split(/\s+/).filter(Boolean)

/**
 * The pages that mention every word of the filter, anywhere, in any case. Pages with the words in their title come first. No words
 * match every page.
 */
export function filterPages(from: readonly HelpPage[], q: string): Match[] {
  const words = wordsOf(q)
  const found = from
    .filter((p) => words.every((w) => p.haystack.includes(w)))
    .map((page, order) => {
      const title = page.title.toLowerCase()
      const score = words.filter((w) => title.includes(w)).length
      return { page, order, score, snippet: snippetOf(page, words) }
    })
  found.sort((a, b) => b.score - a.score || a.order - b.order)
  return found.map(({ page, snippet }) => ({ page, snippet }))
}

function snippetOf(page: HelpPage, words: string[]): string {
  if (!words.length) return page.summary
  const lower = page.haystack
  const at = words.map((w) => lower.indexOf(w)).filter((i) => i >= 0)
  if (!at.length) return page.summary
  const i = Math.min(...at)
  // The haystack is lower case, so the words are cut from the page's own text by position.
  const text = `${page.title} ${page.summary} ${textOf(page.blocks)}`
  const from = Math.max(0, i - 50)
  const to = Math.min(text.length, i + 90)
  return `${from > 0 ? '…' : ''}${text.slice(from, to).trim()}${to < text.length ? '…' : ''}`
}
