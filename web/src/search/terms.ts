// Editing a query as text: the facet rail and the timeline add and remove terms of the query language (docs/spec/05
// §1) without ever parsing it. They only touch whole top-level terms, so a phrase or a group written by the person is
// left as they wrote it. The server is the one that understands the language; these helpers only keep its text tidy.

/** Splits a query into its top-level terms. A quoted phrase or a parenthesised group stays one term. */
export function splitTerms(query: string): string[] {
  const out: string[] = []
  let cur = ''
  let quoted = false
  let depth = 0
  for (let i = 0; i < query.length; i++) {
    const c = query[i]!
    if (quoted) {
      cur += c
      if (c === '\\' && i + 1 < query.length) cur += query[++i]!
      else if (c === '"') quoted = false
      continue
    }
    if (c === '"') quoted = true
    else if (c === '(') depth++
    else if (c === ')') depth = Math.max(0, depth - 1)
    if (/\s/.test(c) && depth === 0 && !quoted) {
      if (cur) out.push(cur)
      cur = ''
      continue
    }
    cur += c
  }
  if (cur) out.push(cur)
  return out
}

/** A `field:value` term: its field, its value with quotes removed, and whether it is negated. */
export function fieldTerm(term: string): { field: string; value: string; negated: boolean } | null {
  const m = /^(-?)([a-zA-Z][a-zA-Z0-9_]*):(.*)$/.exec(term)
  if (!m) return null
  let value = m[3]!
  if (value.length >= 2 && value.startsWith('"') && value.endsWith('"')) value = unescapePhrase(value.slice(1, -1))
  return { field: m[2]!.toLowerCase(), value, negated: m[1] === '-' }
}

/** Writes a value so that it reads back whole: quoted when it has a space, a bracket or a quote in it. */
export function quoteValue(value: string): string {
  if (value !== '' && !/[\s()"\\]/.test(value)) return value
  return `"${value.replace(/["\\]/g, '\\$&')}"`
}

function unescapePhrase(s: string): string {
  return s.replace(/\\(.)/g, '$1')
}

/** Whether the query already has this term, with the value compared without case (folders are not case-sensitive). */
function sameTerm(term: string, field: string, value: string): boolean {
  const f = fieldTerm(term)
  return !!f && !f.negated && f.field === field && f.value.toLowerCase() === value.toLowerCase()
}

/** Adds `field:value` if the query does not have it, and takes it out if it does. */
export function toggleField(query: string, field: string, value: string): string {
  const terms = splitTerms(query)
  const has = terms.some((t) => sameTerm(t, field, value))
  const kept = terms.filter((t) => !sameTerm(t, field, value))
  if (!has) kept.push(`${field}:${quoteValue(value)}`)
  return kept.join(' ')
}

/** Takes out every top-level term of the given fields, whatever their value or negation. */
export function removeFields(query: string, fields: readonly string[]): string {
  return splitTerms(query)
    .filter((t) => {
      const f = fieldTerm(t)
      return !(f && fields.includes(f.field))
    })
    .join(' ')
}

/** The term of a field written as a month (`date:2025-03`), if the query has one. */
export function monthOf(query: string): string | null {
  for (const t of splitTerms(query)) {
    const f = fieldTerm(t)
    if (f && !f.negated && f.field === 'date' && /^\d{4}-\d{2}$/.test(f.value)) return f.value
  }
  return null
}

/** The date terms the timeline owns: choosing a month replaces them. */
export const DATE_FIELDS = ['date', 'after', 'before', 'newer', 'older'] as const

/**
 * Chooses a month on the timeline: the query's date terms become `date:yyyy-mm`. Choosing the month that is already
 * chosen takes the date term out again.
 */
export function chooseMonth(query: string, month: string): string {
  if (monthOf(query) === month) return removeFields(query, DATE_FIELDS)
  const rest = removeFields(query, DATE_FIELDS)
  return [rest, `date:${month}`].filter(Boolean).join(' ')
}

/** Whether the query has this term (not negated), with the value compared without case. */
export function hasTerm(query: string, field: string, value: string): boolean {
  return splitTerms(query).some((t) => sameTerm(t, field, value))
}

/** The term at the end of the text, which is the one a person is typing. */
export interface TypedTerm {
  /** Where the term starts in the text (after any minus). */
  start: number
  negated: boolean
  /** The field, when the term has a colon: `from` in `from:ali`. */
  field: string | null
  /** What has been typed after the colon, or the whole word when there is no colon. */
  value: string
}

/**
 * Reads the term being typed, or null when there is nothing to complete: the text ends in a space, or inside a quote
 * (a phrase is being written, and nothing finishes that for the person).
 */
export function termBeingTyped(text: string): TypedTerm | null {
  let quotes = 0
  for (let i = 0; i < text.length; i++) if (text[i] === '"' && text[i - 1] !== '\\') quotes++
  if (quotes % 2 === 1) return null
  let i = text.length
  while (i > 0 && !/[\s(]/.test(text[i - 1]!)) i--
  const token = text.slice(i)
  if (!token) return null
  const negated = token.startsWith('-')
  const body = negated ? token.slice(1) : token
  const m = /^([a-zA-Z][a-zA-Z0-9_]*):(.*)$/.exec(body)
  const start = i + (negated ? 1 : 0)
  if (m) return { start, negated, field: m[1]!.toLowerCase(), value: m[2]! }
  return { start, negated, field: null, value: body }
}

/** Puts a completion in place of the term being typed. A value ends with a space, so the next term can start. */
export function completeTerm(text: string, term: TypedTerm, completion: string, endsTerm: boolean): string {
  return text.slice(0, term.start) + completion + (endsTerm ? ' ' : '')
}
