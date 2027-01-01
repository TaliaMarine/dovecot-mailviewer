import { describe, expect, it } from 'vitest'
import { completions, describeAction, parseChain, splitSteps } from './chain'

const known = { tags: ['Invoices', 'Clients/Acme', '2026 Taxes'], cases: ['Bookkeeping', 'Dispute with the landlord'] }

describe('splitting a line into steps', () => {
  it('splits at › and at a > with spaces around it, and not inside quotes', () => {
    expect(splitSteps('from:acme › tag x')).toEqual(['from:acme', 'tag x'])
    expect(splitSteps('from:acme > tag x > case y')).toEqual(['from:acme', 'tag x', 'case y'])
    expect(splitSteps('"a › b" › tag x')).toEqual(['"a › b"', 'tag x'])
  })
  it('leaves a comparison in a search alone', () => {
    expect(splitSteps('size:>1mb › tag x')).toEqual(['size:>1mb', 'tag x'])
  })
})

describe('reading a chain', () => {
  it('selects, then tags, then puts in a case, with the names as they were made', () => {
    const c = parseChain('from:acme › tag invoices › case "dispute WITH the landlord"', known)
    expect(c.problems).toEqual([])
    expect(c.query).toBe('from:acme')
    expect(c.actions).toEqual([
      { kind: 'tag.add', name: 'Invoices' },
      { kind: 'case.add', name: 'Dispute with the landlord' },
    ])
  })
  it('takes "select" as an optional word and knows the removing verbs', () => {
    const c = parseChain('select has:pdf › untag 2026 taxes › uncase bookkeeping', known)
    expect(c.problems).toEqual([])
    expect(c.actions.map((a) => a.kind)).toEqual(['tag.remove', 'case.remove'])
    expect(c.query).toBe('has:pdf')
  })
  it('uses the search on the screen when the line starts with an action', () => {
    const c = parseChain('tag Invoices', known, 'from:acme')
    expect(c.query).toBe('from:acme')
    expect(c.problems).toEqual([])
    expect(parseChain('tag Invoices', known, '').problems.join(' ')).toMatch(/Start with a search/)
  })
  it('says what is wrong in words', () => {
    expect(parseChain('from:acme › tag nope', known).problems[0]).toMatch(/no tag named “nope”/)
    expect(parseChain('from:acme › frob x', known).problems[0]).toMatch(/not an action/)
    expect(parseChain('from:acme › tag', known).problems[0]).toMatch(/which tag/)
    expect(parseChain('from:acme', known).problems[0]).toMatch(/Add an action/)
  })
  it('describes an action', () => {
    expect(describeAction({ kind: 'case.add', name: 'X' })).toBe('put in the case X')
  })
})

describe('completing a line', () => {
  it('offers the verbs after a step, and the names after a verb', () => {
    expect(completions('from:acme › t', known).map((c) => c.label)).toEqual(['tag'])
    expect(completions('from:acme › tag inv', known).map((c) => c.label)).toEqual(['Invoices'])
    expect(completions('from:acme › tag inv', known)[0]!.text).toBe('from:acme › tag Invoices')
    expect(completions('from:acme › case dis', known)[0]!.text).toBe('from:acme › case "Dispute with the landlord"')
  })
  it('offers nothing while the first step is a search in progress', () => {
    expect(completions('from:acme', known)).toEqual([])
    expect(completions('', known)).toEqual([])
  })
})
