import { describe, expect, it } from 'vitest'
import { click, columnsOf, keepListed, moveFocus, none, toggle } from './selection'

const order = ['a', 'b', 'c', 'd', 'e']
const set = (p: { selected: Set<string> }) => [...p.selected].sort()

describe('choosing files', () => {
  it('a plain click takes that file alone', () => {
    const p = click(order, click(order, none(), 'b', {}), 'd', {})
    expect(set(p)).toEqual(['d'])
    expect(p.anchor).toBe('d')
  })
  it('ctrl toggles one and keeps the others', () => {
    let p = click(order, none(), 'a', {})
    p = click(order, p, 'c', { ctrl: true })
    expect(set(p)).toEqual(['a', 'c'])
    p = click(order, p, 'a', { ctrl: true })
    expect(set(p)).toEqual(['c'])
  })
  it('shift takes the range from the anchor, in either direction, and keeps the anchor', () => {
    let p = click(order, none(), 'b', {})
    p = click(order, p, 'd', { shift: true })
    expect(set(p)).toEqual(['b', 'c', 'd'])
    p = click(order, p, 'a', { shift: true })
    expect(set(p)).toEqual(['a', 'b'])
    expect(p.anchor).toBe('b')
  })
  it('ctrl and shift add a range to what was chosen', () => {
    let p = click(order, none(), 'a', {})
    p = click(order, p, 'e', { ctrl: true })
    p = click(order, p, 'c', { ctrl: true, shift: true })
    expect(set(p)).toEqual(['a', 'c', 'd', 'e'])
  })
  it('shift with no anchor is a plain click, and a file that is not listed changes nothing', () => {
    expect(set(click(order, none(), 'c', { shift: true }))).toEqual(['c'])
    const p = click(order, click(order, none(), 'a', {}), 'zzz', { shift: true })
    expect(set(p)).toEqual(['a'])
  })
  it('space toggles the file that has the focus and keeps the rest', () => {
    const p = toggle(toggle(click(order, none(), 'a', {}), 'c'), 'a')
    expect(set(p)).toEqual(['c'])
  })
  it('forgets files that a new page no longer lists', () => {
    const p = keepListed({ selected: new Set(['a', 'x']), anchor: 'x' }, order)
    expect(set(p)).toEqual(['a'])
    expect(p.anchor).toBeNull()
  })
})

describe('moving the focus', () => {
  it('moves by one in a list, and stays in its ends', () => {
    expect(moveFocus(0, 5, 1, 'ArrowDown')).toBe(1)
    expect(moveFocus(4, 5, 1, 'ArrowDown')).toBe(4)
    expect(moveFocus(0, 5, 1, 'ArrowUp')).toBe(0)
    expect(moveFocus(2, 5, 1, 'Home')).toBe(0)
    expect(moveFocus(2, 5, 1, 'End')).toBe(4)
    expect(moveFocus(0, 0, 1, 'ArrowDown')).toBeNull()
  })
  it('leaves Left and Right to the page in a list, and uses them in a grid', () => {
    expect(moveFocus(2, 9, 1, 'ArrowRight')).toBeNull()
    expect(moveFocus(2, 9, 3, 'ArrowRight')).toBe(3)
    expect(moveFocus(2, 9, 3, 'ArrowLeft')).toBe(1)
    expect(moveFocus(2, 9, 3, 'ArrowDown')).toBe(5)
    expect(moveFocus(7, 9, 3, 'ArrowDown')).toBe(8)
    expect(moveFocus(4, 9, 3, 'ArrowUp')).toBe(1)
    expect(moveFocus(1, 30, 3, 'PageDown')).toBe(11)
  })
  it('ignores keys that are not moves', () => {
    for (const k of ['a', 'Enter', ' ', 'Tab', 'o']) expect(moveFocus(1, 5, 1, k)).toBeNull()
  })
  it('counts the files in a row of the grid from where they sit', () => {
    expect(columnsOf([0, 0, 0, 120, 120, 120])).toBe(3)
    expect(columnsOf([0, 0])).toBe(2)
    expect(columnsOf([0, 50, 100])).toBe(1)
    expect(columnsOf([])).toBe(1)
  })
})
