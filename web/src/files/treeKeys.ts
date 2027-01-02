// The keyboard of the directory tree: the ARIA tree pattern, as a function of the rows that are showing and the key pressed. It holds no
// state, so it can be tested without a page.
import { pathKey, type FileDir } from './state'

/** One row of the tree that is showing. */
export interface TreeRow {
  key: string
  dir: FileDir
  /** The depth, from 1. */
  level: number
  /** The place among the siblings, from 1, and how many there are. */
  pos: number
  size: number
  /** It has directories below it. */
  expandable: boolean
  expanded: boolean
  parentKey: string | null
}

/**
 * The rows that show: the children of the root, and the children of every open directory whose children are known. A directory that is
 * open but whose children are still being asked for shows no rows below it yet.
 */
export function buildRows(children: (key: string) => readonly FileDir[] | undefined, expanded: ReadonlySet<string>): TreeRow[] {
  const out: TreeRow[] = []
  const walk = (key: string, level: number, parentKey: string | null) => {
    const kids = children(key) ?? []
    kids.forEach((dir, i) => {
      const k = pathKey(dir.path)
      const open = dir.has_children && expanded.has(k)
      out.push({ key: k, dir, level, pos: i + 1, size: kids.length, expandable: dir.has_children, expanded: open, parentKey })
      if (open) walk(k, level + 1, k)
    })
  }
  walk('', 1, null)
  return out
}

export type TreeAction =
  | { type: 'focus'; key: string }
  | { type: 'expand'; key: string }
  | { type: 'collapse'; key: string }
  | { type: 'open'; key: string }
  | { type: 'none' }

const NONE: TreeAction = { type: 'none' }

/** What a key does to the row that has the focus. Keys the tree does not use are `none`, and the page keeps them. */
export function treeKey(rows: readonly TreeRow[], focusKey: string | null, key: string): TreeAction {
  if (!rows.length) return NONE
  const at = Math.max(0, rows.findIndex((r) => r.key === focusKey))
  const row = rows[at]!
  switch (key) {
    case 'ArrowDown':
      return at + 1 < rows.length ? { type: 'focus', key: rows[at + 1]!.key } : NONE
    case 'ArrowUp':
      return at > 0 ? { type: 'focus', key: rows[at - 1]!.key } : NONE
    case 'Home':
      return { type: 'focus', key: rows[0]!.key }
    case 'End':
      return { type: 'focus', key: rows[rows.length - 1]!.key }
    case 'ArrowRight':
      if (row.expandable && !row.expanded) return { type: 'expand', key: row.key }
      if (row.expanded && rows[at + 1]?.parentKey === row.key) return { type: 'focus', key: rows[at + 1]!.key }
      return NONE
    case 'ArrowLeft':
      if (row.expanded) return { type: 'collapse', key: row.key }
      return row.parentKey !== null ? { type: 'focus', key: row.parentKey } : NONE
    case 'Enter':
    case ' ':
      return { type: 'open', key: row.key }
    default:
      return NONE
  }
}
