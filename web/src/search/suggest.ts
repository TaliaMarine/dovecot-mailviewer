import type { createApi } from '@/api/client'
import { quoteValue, type TypedTerm } from './terms'

type Api = ReturnType<typeof createApi>

/** One thing the search box can offer to complete the term being typed. */
export interface Completion {
  id: string
  /** How to show it. */
  label: string
  /** A few words on what it is: for a field, what it finds. */
  hint?: string
  /** How many messages it holds, when the server counted. */
  count?: number
  /** What replaces the term being typed. */
  completion: string
  /** A value ends the term, so a space follows; a field name does not, since its value comes next. */
  endsTerm: boolean
}

/** The fields of the search language that the index can answer (docs/spec/05 §1), with what each finds. */
export const FIELDS: readonly { name: string; hint: string }[] = [
  { name: 'from', hint: 'who sent it' },
  { name: 'to', hint: 'who it was sent to' },
  { name: 'cc', hint: 'who was copied' },
  { name: 'participant', hint: 'anyone on it' },
  { name: 'subject', hint: 'words in the subject' },
  { name: 'body', hint: 'words in the text' },
  { name: 'in', hint: 'a folder' },
  { name: 'is', hint: 'flagged, read, unread …' },
  { name: 'has', hint: 'attachment' },
  { name: 'after', hint: 'a date, 2025-03-01' },
  { name: 'before', hint: 'a date, 2025-06-30' },
  { name: 'date', hint: 'a year or a month, 2025-03' },
  { name: 'newer', hint: 'an age, 30d' },
  { name: 'older', hint: 'an age, 2y' },
  { name: 'size', hint: 'a size, >5MB' },
  { name: 'list', hint: 'a mailing list' },
  { name: 'lens', hint: 'one of your lenses' },
  { name: 'thread', hint: 'a conversation, by its number' },
]

const FIXED: Record<string, readonly string[]> = {
  is: ['flagged', 'answered', 'read', 'unread', 'draft', 'ignored'],
  has: ['attachment'],
  in: ['any', 'ignored', 'inbox', 'sent', 'archive', 'trash', 'junk', 'drafts'],
}

/** The fields whose values the server suggests, by counting the index. */
const FROM_SERVER = new Set(['from', 'to', 'cc', 'in'])

const MAX = 8

const startsWith = (value: string, prefix: string) => value.toLowerCase().startsWith(prefix.toLowerCase())

/**
 * Builds the function that answers "what could finish this term?". It asks the server for people and folders (so the
 * counts are the index's), and offers the rest from what it knows. A failed request offers nothing: the box must
 * never get in the way of typing.
 */
export function createSuggester(client: Api, lensNames: () => readonly string[]) {
  return async function suggest(term: TypedTerm): Promise<Completion[]> {
    if (term.field === null) {
      if (term.value.length === 0) return []
      return FIELDS.filter((f) => startsWith(f.name, term.value) && f.name !== term.value.toLowerCase())
        .slice(0, MAX)
        .map((f) => ({ id: `field:${f.name}`, label: `${f.name}:`, hint: f.hint, completion: `${f.name}:`, endsTerm: false }))
    }
    const field = term.field
    const fixed = (FIXED[field] ?? []).filter((v) => startsWith(v, term.value) && v !== term.value.toLowerCase())
    const out: Completion[] = []
    if (FROM_SERVER.has(field)) {
      try {
        const res = await client.GET('/search/suggest', { params: { query: { field: field as 'from' | 'to' | 'cc' | 'in', prefix: term.value } } })
        for (const s of res.data?.suggestions ?? []) {
          out.push({ id: `${field}:${s.value}`, label: s.label, count: s.count, completion: `${field}:${quoteValue(s.value)}`, endsTerm: true })
        }
      } catch {
        // nothing to offer from the server
      }
    }
    for (const v of fixed) {
      if (!out.some((c) => c.id === `${field}:${v}` || c.id.toLowerCase() === `${field}:${v}`)) {
        out.push({ id: `${field}:${v}`, label: v, completion: `${field}:${v}`, endsTerm: true })
      }
    }
    if (field === 'lens') {
      for (const name of lensNames()) {
        if (startsWith(name, term.value)) out.push({ id: `lens:${name}`, label: name, completion: `lens:${quoteValue(name)}`, endsTerm: true })
      }
    }
    return out.slice(0, MAX)
  }
}
