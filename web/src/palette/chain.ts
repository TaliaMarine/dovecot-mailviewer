// The command palette's chained actions (docs/spec/12 §7, 20 P3): one line that selects messages and then does things to them,
// each step after a ›  (or a " > " with spaces around it, for keyboards that have no ›):
//
//   from:acme › tag Invoices › case Bookkeeping
//
// The first step is a search in the search language. A chain that starts with an action uses the search on the screen.

export type ChainKind = 'tag.add' | 'tag.remove' | 'case.add' | 'case.remove'

export interface ChainAction {
  kind: ChainKind
  /** The name as the person has it (capitals as written when the tag or case was made). */
  name: string
}

export interface Known {
  tags: readonly string[]
  cases: readonly string[]
}

export interface Chain {
  /** The search that selects the messages, or '' when there is none. */
  query: string
  actions: ChainAction[]
  /** What is wrong with the line, in words. Empty when it can be run. */
  problems: string[]
}

/** Splits a line at › and at " > ", leaving alone those inside double quotes. */
export function splitSteps(line: string): string[] {
  const out: string[] = []
  let cur = ''
  let quoted = false
  for (let i = 0; i < line.length; i++) {
    const c = line[i]!
    if (c === '\\' && quoted) {
      cur += c + (line[++i] ?? '')
      continue
    }
    if (c === '"') quoted = !quoted
    if (!quoted && (c === '›' || (c === '>' && line[i - 1] === ' ' && line[i + 1] === ' '))) {
      out.push(cur.trim())
      cur = ''
      continue
    }
    cur += c
  }
  out.push(cur.trim())
  return out
}

const VERBS: Record<string, ChainKind> = { tag: 'tag.add', untag: 'tag.remove', case: 'case.add', uncase: 'case.remove' }

/** The verbs the palette offers, in the order it shows them. */
export const VERB_HELP: { verb: string; what: string }[] = [
  { verb: 'tag', what: 'add a tag' },
  { verb: 'untag', what: 'take a tag off' },
  { verb: 'case', what: 'put in a case' },
  { verb: 'uncase', what: 'take out of a case' },
]

function unquote(s: string): string {
  const t = s.trim()
  return t.length >= 2 && t.startsWith('"') && t.endsWith('"') ? t.slice(1, -1).replace(/\\(.)/g, '$1') : t
}

/** Reads a line. `screenQuery` is the search on the screen, used when the line has no selecting step. */
export function parseChain(line: string, known: Known, screenQuery = ''): Chain {
  const steps = splitSteps(line).filter((s, i, all) => s !== '' || i < all.length - 1)
  const chain: Chain = { query: '', actions: [], problems: [] }
  let rest = steps
  const first = steps[0] ?? ''
  const firstWord = first.split(/\s+/, 1)[0]!.toLowerCase()
  const startsWithAction = firstWord in VERBS
  if (startsWithAction) {
    chain.query = screenQuery.trim()
  } else {
    chain.query = first.replace(/^select\s+/i, '').trim()
    rest = steps.slice(1)
  }
  if (chain.query === '') chain.problems.push('Start with a search, such as from:acme, or search first.')
  for (const step of rest) {
    if (step === '') {
      chain.problems.push('A step is empty.')
      continue
    }
    const m = /^(\S+)\s*(.*)$/s.exec(step)!
    const kind = VERBS[m[1]!.toLowerCase()]
    if (!kind) {
      chain.problems.push(`“${m[1]}” is not an action. Use tag, untag, case or uncase.`)
      continue
    }
    const wanted = unquote(m[2]!)
    if (wanted === '') {
      chain.problems.push(`Say which ${kind.startsWith('tag') ? 'tag' : 'case'}.`)
      continue
    }
    const list = kind.startsWith('tag') ? known.tags : known.cases
    const found = list.find((n) => n.toLowerCase() === wanted.toLowerCase())
    if (!found) {
      chain.problems.push(`There is no ${kind.startsWith('tag') ? 'tag' : 'case'} named “${wanted}”. Make it first.`)
      continue
    }
    chain.actions.push({ kind, name: found })
  }
  if (chain.actions.length === 0 && chain.problems.length === 0) chain.problems.push('Add an action: tag, untag, case or uncase.')
  return chain
}

/** What each action does, in words, for the screen reader and the summary. */
export function describeAction(a: ChainAction): string {
  switch (a.kind) {
    case 'tag.add':
      return `add the tag ${a.name}`
    case 'tag.remove':
      return `take the tag ${a.name} off`
    case 'case.add':
      return `put in the case ${a.name}`
    case 'case.remove':
      return `take out of the case ${a.name}`
  }
}

/** Completions for the last step of a line: the verbs, or the tags or cases a verb takes. */
export function completions(line: string, known: Known): { text: string; label: string; detail?: string }[] {
  const steps = splitSteps(line)
  const last = steps[steps.length - 1] ?? ''
  const head = steps.slice(0, -1)
  const prefix = head.length ? head.join(' › ') + ' › ' : ''
  const m = /^(\S+)\s+(.*)$/s.exec(last)
  if (m && m[1]!.toLowerCase() in VERBS) {
    const verb = m[1]!.toLowerCase()
    const typed = unquote(m[2]!).toLowerCase()
    const list = verb.startsWith('tag') || verb === 'untag' ? known.tags : known.cases
    const quote = (n: string) => (/[\s›>"]/.test(n) ? `"${n.replace(/["\\]/g, '\\$&')}"` : n)
    return list.filter((n) => n.toLowerCase().includes(typed)).slice(0, 8).map((n) => ({ text: `${prefix}${verb} ${quote(n)}`, label: n, detail: verb.startsWith('tag') || verb === 'untag' ? 'tag' : 'case' }))
  }
  if (head.length === 0 && /\s/.test(last)) return []
  const typed = last.toLowerCase()
  if (head.length === 0 && typed === '') return []
  return VERB_HELP.filter((v) => v.verb.startsWith(typed) && v.verb !== typed).map((v) => ({ text: `${prefix}${v.verb} `, label: v.verb, detail: v.what }))
}
