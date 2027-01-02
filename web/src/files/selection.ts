// Choosing files in the list: click, shift-click, ctrl-click, space and the arrows. Pure functions over the order of the files that are
// showing, so that they can be tested without a page.

export interface Picked {
  selected: Set<string>
  /** Where a range starts. */
  anchor: string | null
}

export const none = (): Picked => ({ selected: new Set(), anchor: null })

/** A click. Shift takes the range from the anchor, ctrl (or the command key) toggles one, a plain click takes that one alone. */
export function click(order: readonly string[], now: Picked, id: string, mods: { shift?: boolean; ctrl?: boolean }): Picked {
  if (mods.shift && now.anchor !== null && order.includes(now.anchor)) {
    const a = order.indexOf(now.anchor)
    const b = order.indexOf(id)
    if (b < 0) return now
    const range = order.slice(Math.min(a, b), Math.max(a, b) + 1)
    return { selected: new Set(mods.ctrl ? [...now.selected, ...range] : range), anchor: now.anchor }
  }
  if (mods.ctrl) {
    const next = new Set(now.selected)
    if (!next.delete(id)) next.add(id)
    return { selected: next, anchor: id }
  }
  return { selected: new Set([id]), anchor: id }
}

/** Space: toggles the file that has the focus and keeps the others. */
export const toggle = (now: Picked, id: string): Picked => click([], now, id, { ctrl: true })

/** Files that are no longer listed leave the selection (a page was read again). */
export function keepListed(now: Picked, order: readonly string[]): Picked {
  const listed = new Set(order)
  const selected = new Set([...now.selected].filter((s) => listed.has(s)))
  return { selected, anchor: now.anchor !== null && listed.has(now.anchor) ? now.anchor : null }
}

/** How many files are in a row of the grid: those that start at the height of the first one. */
export function columnsOf(tops: readonly number[]): number {
  if (!tops.length) return 1
  const first = tops[0]!
  const n = tops.findIndex((t) => t !== first)
  return n < 0 ? tops.length : Math.max(1, n)
}

/**
 * Where a key moves the focus in a list or a grid of `count` files with `columns` in a row. Returns the new index, or null when the key
 * is not a move.
 */
export function moveFocus(index: number, count: number, columns: number, key: string): number | null {
  if (count === 0) return null
  const last = count - 1
  const at = Math.min(Math.max(index, 0), last)
  switch (key) {
    case 'ArrowDown':
      return Math.min(last, at + columns)
    case 'ArrowUp':
      return Math.max(0, at - columns)
    case 'ArrowRight':
      return columns > 1 ? Math.min(last, at + 1) : null
    case 'ArrowLeft':
      return columns > 1 ? Math.max(0, at - 1) : null
    case 'Home':
      return 0
    case 'End':
      return last
    case 'PageDown':
      return Math.min(last, at + Math.max(columns, 10))
    case 'PageUp':
      return Math.max(0, at - Math.max(columns, 10))
    default:
      return null
  }
}
