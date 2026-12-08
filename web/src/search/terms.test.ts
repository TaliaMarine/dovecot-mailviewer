import { describe, expect, it } from 'vitest'
import { chooseMonth, completeTerm, fieldTerm, hasTerm, monthOf, quoteValue, removeFields, splitTerms, termBeingTyped, toggleField } from './terms'

describe('splitTerms', () => {
  it('splits on spaces and keeps phrases and groups whole', () => {
    expect(splitTerms('from:alice "budget review" (a OR b) -tag:done')).toEqual(['from:alice', '"budget review"', '(a OR b)', '-tag:done'])
    expect(splitTerms('  spaced   out  ')).toEqual(['spaced', 'out'])
    expect(splitTerms('')).toEqual([])
  })

  it('does not split inside a phrase with an escaped quote', () => {
    expect(splitTerms('subject:"a \\" b" c')).toEqual(['subject:"a \\" b"', 'c'])
  })
})

describe('fieldTerm', () => {
  it('reads field, value and negation', () => {
    expect(fieldTerm('in:"Projects/Q4"')).toEqual({ field: 'in', value: 'Projects/Q4', negated: false })
    expect(fieldTerm('-has:attachment')).toEqual({ field: 'has', value: 'attachment', negated: true })
    expect(fieldTerm('FROM:Alice')).toEqual({ field: 'from', value: 'Alice', negated: false })
    expect(fieldTerm('budget')).toBeNull()
  })
})

describe('toggleField', () => {
  it('adds a folder term and takes it out again', () => {
    const once = toggleField('budget', 'in', 'Archive')
    expect(once).toBe('budget in:Archive')
    expect(toggleField(once, 'in', 'Archive')).toBe('budget')
  })

  it('compares folder names without case, so INBOX and inbox are the same', () => {
    expect(toggleField('in:INBOX budget', 'in', 'inbox')).toBe('budget')
  })

  it('quotes a folder name that has a space or a slash in it', () => {
    expect(toggleField('', 'in', 'Projects/Q4')).toBe('in:Projects/Q4')
    expect(toggleField('', 'in', 'Old Mail')).toBe('in:"Old Mail"')
  })

  it('leaves the rest of the query exactly as it was written', () => {
    expect(toggleField('subject:"budget  review" (a OR b)', 'has', 'attachment')).toBe('subject:"budget  review" (a OR b) has:attachment')
  })

  it('does not take out a negated term of the same field', () => {
    expect(toggleField('-in:Archive', 'in', 'Archive')).toBe('-in:Archive in:Archive')
  })
})

describe('quoteValue', () => {
  it('quotes only what would not read back whole', () => {
    expect(quoteValue('alice@acme.test')).toBe('alice@acme.test')
    expect(quoteValue('a b')).toBe('"a b"')
    expect(quoteValue('say "hi"')).toBe('"say \\"hi\\""')
    expect(quoteValue('')).toBe('""')
  })
})

describe('removeFields', () => {
  it('takes out every term of the fields, whatever their value', () => {
    expect(removeFields('after:2025-01-01 budget before:2026 date:2025-03 -in:Archive', ['after', 'before', 'date'])).toBe('budget -in:Archive')
  })
})

describe('the timeline month', () => {
  it('reads the month the query has', () => {
    expect(monthOf('budget date:2025-03')).toBe('2025-03')
    expect(monthOf('budget after:2025-03-01')).toBeNull()
    expect(monthOf('-date:2025-03')).toBeNull()
  })

  it('chooses a month in place of the query’s date terms', () => {
    expect(chooseMonth('budget after:2019-01-01 before:2020', '2025-03')).toBe('budget date:2025-03')
  })

  it('takes the month out again when it is chosen twice', () => {
    expect(chooseMonth('budget date:2025-03', '2025-03')).toBe('budget')
  })

  it('moves from one month to another', () => {
    expect(chooseMonth('date:2025-03', '2025-04')).toBe('date:2025-04')
  })
})

describe('hasTerm', () => {
  it('says whether the query has the term as written, without case', () => {
    expect(hasTerm('in:INBOX budget', 'in', 'inbox')).toBe(true)
    expect(hasTerm('-in:INBOX budget', 'in', 'INBOX')).toBe(false)
    expect(hasTerm('has:attachment', 'has', 'attachment')).toBe(true)
    expect(hasTerm('budget', 'in', 'INBOX')).toBe(false)
  })
})

describe('termBeingTyped', () => {
  it('reads a field and its value, with or without a minus', () => {
    expect(termBeingTyped('budget from:ali')).toEqual({ start: 7, negated: false, field: 'from', value: 'ali' })
    expect(termBeingTyped('budget -in:Arch')).toEqual({ start: 8, negated: true, field: 'in', value: 'Arch' })
    expect(termBeingTyped('FROM:')).toEqual({ start: 0, negated: false, field: 'from', value: '' })
  })

  it('reads a plain word as a possible field name', () => {
    expect(termBeingTyped('budget fr')).toEqual({ start: 7, negated: false, field: null, value: 'fr' })
  })

  it('starts a term after a bracket', () => {
    expect(termBeingTyped('(a OR from:b')).toEqual({ start: 6, negated: false, field: 'from', value: 'b' })
  })

  it('finds nothing to complete after a space or inside a quote', () => {
    expect(termBeingTyped('budget ')).toBeNull()
    expect(termBeingTyped('')).toBeNull()
    expect(termBeingTyped('subject:"budget rev')).toBeNull()
    expect(termBeingTyped('"quoted" fro')).toEqual({ start: 9, negated: false, field: null, value: 'fro' })
  })
})

describe('completeTerm', () => {
  it('replaces the term being typed, and leaves a space after a value', () => {
    const text = 'budget -from:al'
    const term = termBeingTyped(text)!
    expect(completeTerm(text, term, 'from:alice@acme.test', true)).toBe('budget -from:alice@acme.test ')
  })

  it('leaves no space after a field name, so its value can follow', () => {
    const text = 'budget fr'
    expect(completeTerm(text, termBeingTyped(text)!, 'from:', false)).toBe('budget from:')
  })
})
