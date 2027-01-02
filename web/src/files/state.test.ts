import { describe, expect, it } from 'vitest'
import {
  blankState, dirLabel, directoryQuery, fileIds, filesText, pathKey, pathText, prefixes, readState, sameState, writeState, type FilesState,
} from './state'

const SHA = 'a'.repeat(64)

describe('the state in the address', () => {
  it('round-trips through the query, with every default left out', () => {
    const s: FilesState = { root: 'person', path: ['acme.be', 'jan@acme.be'], fq: 'ext:pdf attachment:invoice', file: SHA, recursive: true }
    const back = readState(writeState(s))
    expect(back).toEqual(s)
    expect(writeState(blankState())).toEqual({ root: 'label', path: undefined, fq: undefined, file: undefined, recursive: undefined })
  })

  it('writes a path as one parameter for each level, so that slashes, commas and accents are not an issue', () => {
    const s = { ...blankState(), path: ['Clients', 'Acme, Inc/EU', 'été 2025'] }
    const q = writeState(s)
    expect(q.path).toEqual(['Clients', 'Acme, Inc/EU', 'été 2025'])
    expect(readState({ path: q.path })).toMatchObject({ path: ['Clients', 'Acme, Inc/EU', 'été 2025'] })
    // And through a real URL, as the router writes it.
    const url = new URLSearchParams()
    for (const p of s.path) url.append('path', p)
    expect(readState({ path: url.getAll('path') }).path).toEqual(s.path)
  })

  it('reads one path parameter as a path of one, and a missing one as the root', () => {
    expect(readState({ path: 'Clients' }).path).toEqual(['Clients'])
    expect(readState({}).path).toEqual([])
    expect(readState({ path: ['', 'a', null as unknown as string] }).path).toEqual(['a'])
  })

  it('never trusts the address: an unknown root, a file that is no hash, and a path that is too deep become defaults', () => {
    expect(readState({ root: 'nonsense', file: 'not-a-hash', recursive: 'yes' })).toEqual(blankState())
    expect(readState({ path: Array.from({ length: 30 }, (_, i) => `p${i}`) }).path).toHaveLength(12)
    expect(readState({ file: SHA.toUpperCase() }).file).toBe('')
  })

  it('compares states by what they say', () => {
    expect(sameState(blankState(), { ...blankState(), fq: '  ' })).toBe(true)
    expect(sameState(blankState(), { ...blankState(), path: ['a'] })).toBe(false)
    expect(sameState({ ...blankState(), path: ['a', 'b'] }, { ...blankState(), path: ['a', 'c'] })).toBe(false)
  })

  it('keys directories without regard to case, as the server matches them', () => {
    expect(pathKey(['Clients', 'ACME'])).toBe(pathKey(['clients', 'acme']))
    expect(pathKey([])).toBe('')
    expect(prefixes(['a', 'b', 'c'])).toEqual([['a'], ['a', 'b'], ['a', 'b', 'c']])
  })
})

describe('names', () => {
  const dir = (name: string, path: string[], title = '') => ({ name, title, path, pseudo: false })
  it('says a sender by name, a month in words, and a kind of file in plural', () => {
    expect(dirLabel('person', dir('jan@acme.be', ['acme.be', 'jan@acme.be'], 'Jan Peeters'))).toBe('Jan Peeters')
    expect(dirLabel('date', dir('03', ['2025', '03']))).toBe('March (03)')
    expect(dirLabel('date', dir('2025', ['2025']))).toBe('2025')
    expect(dirLabel('type', dir('pdf', ['pdf']))).toBe('PDFs')
    expect(dirLabel('type', dir('pdf', ['pdf', 'pdf']))).toBe('.pdf')
    expect(dirLabel('type', dir('(none)', ['other', '(none)']))).toBe('(none)')
    expect(dirLabel('label', dir('Été', ['Clients', 'Été']))).toBe('Été')
  })
  it('writes a path for the breadcrumb and the announcement', () => {
    expect(pathText('label', [])).toBe('Labels')
    expect(pathText('label', ['Clients', 'Acme'])).toBe('Clients / Acme')
    expect(pathText('type', ['pdf', 'pdf'])).toBe('PDFs / .pdf')
    expect(pathText('person', ['acme.be', 'j@acme.be'], (p) => (p.length === 2 ? 'Jan' : undefined))).toBe('acme.be / Jan')
    expect(filesText(1)).toBe('1 file')
    expect(filesText(12345)).toBe('12,345 files')
  })
})

describe('what a directory selects', () => {
  it('composes the scope, the directory’s search and has:attachment, grouping the scope', () => {
    expect(directoryQuery('', { query: 'tag:"Clients/Acme/*"' })).toBe('tag:"Clients/Acme/*" has:attachment')
    expect(directoryQuery(' ext:pdf OR ext:png ', { query: 'from:@acme.be' })).toBe('(ext:pdf OR ext:png) from:@acme.be has:attachment')
    expect(directoryQuery('attachment:invoice', { query: '-has:tag' })).toBe('(attachment:invoice) -has:tag has:attachment')
  })
  it('is nothing for a directory that cannot be written as a search, and the scope alone at the root', () => {
    expect(directoryQuery('ext:pdf', { query: '' })).toBeNull()
    expect(directoryQuery('ext:pdf', null)).toBe('(ext:pdf) has:attachment')
  })
  it('selects the messages of some files once each', () => {
    const f = (id: number) => ({ latest: { id } }) as never
    expect(fileIds([f(3), f(4), f(3)])).toEqual([3, 4])
  })
})
