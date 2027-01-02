import { describe, expect, it } from 'vitest'
import { pathKey, type FileDir } from './state'
import { buildRows, treeKey } from './treeKeys'

const dir = (path: string[], kids = false, files = 1): FileDir => ({ name: path[path.length - 1]!, path, files, messages: files, has_children: kids, query: '', query_exact: true })
const table: Record<string, FileDir[]> = {
  '': [dir(['Clients'], true, 9), dir(['Personal'], false, 2), dir(['(no label)'], false, 4)],
  [pathKey(['Clients'])]: [dir(['Clients', 'Acme'], true), dir(['Clients', 'Globex'])],
  [pathKey(['Clients', 'Acme'])]: [dir(['Clients', 'Acme', 'Invoices'])],
}
const children = (k: string) => table[k]

describe('the rows of the tree', () => {
  it('shows the root’s children, and the children of every open directory whose children are known', () => {
    expect(buildRows(children, new Set()).map((r) => r.dir.name)).toEqual(['Clients', 'Personal', '(no label)'])
    const open = buildRows(children, new Set([pathKey(['Clients'])]))
    expect(open.map((r) => `${r.level}:${r.dir.name}`)).toEqual(['1:Clients', '2:Acme', '2:Globex', '1:Personal', '1:(no label)'])
    const deep = buildRows(children, new Set([pathKey(['Clients']), pathKey(['Clients', 'Acme'])]))
    expect(deep.map((r) => r.dir.name)).toContain('Invoices')
  })
  it('knows the place among siblings and the parent, for the screen reader', () => {
    const rows = buildRows(children, new Set([pathKey(['Clients'])]))
    const globex = rows.find((r) => r.dir.name === 'Globex')!
    expect([globex.level, globex.pos, globex.size, globex.parentKey]).toEqual([2, 2, 2, pathKey(['Clients'])])
    expect(rows[0]!.expanded).toBe(true)
    expect(rows[3]!.parentKey).toBeNull()
  })
  it('does not open a directory that has nothing below it, and shows nothing below one that is not read yet', () => {
    expect(buildRows(children, new Set([pathKey(['Personal'])])).map((r) => r.dir.name)).toEqual(['Clients', 'Personal', '(no label)'])
    expect(buildRows(() => undefined, new Set(['x']))).toEqual([])
    expect(buildRows((k) => (k === '' ? table['']! : undefined), new Set([pathKey(['Clients'])])).map((r) => r.dir.name)).toEqual(['Clients', 'Personal', '(no label)'])
  })
})

describe('the keys of the tree', () => {
  const rows = buildRows(children, new Set([pathKey(['Clients'])]))
  const k = (name: string) => rows.find((r) => r.dir.name === name)!.key
  it('moves with the arrows, Home and End', () => {
    expect(treeKey(rows, k('Clients'), 'ArrowDown')).toEqual({ type: 'focus', key: k('Acme') })
    expect(treeKey(rows, k('Acme'), 'ArrowUp')).toEqual({ type: 'focus', key: k('Clients') })
    expect(treeKey(rows, k('Clients'), 'ArrowUp')).toEqual({ type: 'none' })
    expect(treeKey(rows, k('(no label)'), 'ArrowDown')).toEqual({ type: 'none' })
    expect(treeKey(rows, k('Acme'), 'Home')).toEqual({ type: 'focus', key: k('Clients') })
    expect(treeKey(rows, k('Acme'), 'End')).toEqual({ type: 'focus', key: k('(no label)') })
  })
  it('opens with Right, then goes in; closes with Left, then goes out', () => {
    expect(treeKey(rows, k('Acme'), 'ArrowRight')).toEqual({ type: 'expand', key: k('Acme') })
    expect(treeKey(rows, k('Clients'), 'ArrowRight')).toEqual({ type: 'focus', key: k('Acme') })
    expect(treeKey(rows, k('Clients'), 'ArrowLeft')).toEqual({ type: 'collapse', key: k('Clients') })
    expect(treeKey(rows, k('Globex'), 'ArrowLeft')).toEqual({ type: 'focus', key: k('Clients') })
    expect(treeKey(rows, k('Personal'), 'ArrowRight')).toEqual({ type: 'none' })
    expect(treeKey(rows, k('Personal'), 'ArrowLeft')).toEqual({ type: 'none' })
  })
  it('opens the directory with Enter and Space, and leaves other keys to the page', () => {
    expect(treeKey(rows, k('Globex'), 'Enter')).toEqual({ type: 'open', key: k('Globex') })
    expect(treeKey(rows, k('Globex'), ' ')).toEqual({ type: 'open', key: k('Globex') })
    for (const key of ['/', 'l', 'o', '[', ']', 'Escape', 'Tab']) expect(treeKey(rows, k('Globex'), key)).toEqual({ type: 'none' })
    expect(treeKey([], null, 'ArrowDown')).toEqual({ type: 'none' })
  })
  it('starts at the first row when nothing has the focus', () => {
    expect(treeKey(rows, null, 'ArrowDown')).toEqual({ type: 'focus', key: k('Acme') })
    expect(treeKey(rows, 'gone', 'Enter')).toEqual({ type: 'open', key: k('Clients') })
  })
})
