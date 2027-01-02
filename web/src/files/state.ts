// The Files place (docs/spec/15): which directory is open, and everything that can be said about it without asking the server.
// The whole state lives in the address, so that a link deep-links and a reload comes back to the same place.
import type { components } from '@/api/schema'
import { KIND_LABELS } from '@/composables/useShelf'

export type FileDir = components['schemas']['FileDir']
export type FileEntry = components['schemas']['FileEntry']
export type FileLocation = components['schemas']['FileLocation']

/** The five hierarchies of the file browser, as the server names them. */
export type FileRoot = 'label' | 'person' | 'folder' | 'date' | 'type'
export const ROOTS: { id: FileRoot; label: string; hint: string }[] = [
  { id: 'label', label: 'Labels', hint: 'Your tags, nested by their slashes' },
  { id: 'person', label: 'People', hint: 'The sender’s organisation, then the sender' },
  { id: 'folder', label: 'Folders', hint: 'The mail folders' },
  { id: 'date', label: 'Dates', hint: 'The year, then the month the mail arrived' },
  { id: 'type', label: 'Types', hint: 'The kind of file, then its extension' },
]
export const ROOT_IDS: readonly FileRoot[] = ROOTS.map((r) => r.id)
export const rootLabel = (r: FileRoot): string => ROOTS.find((x) => x.id === r)!.label

export type FileSort = 'recent' | 'size' | 'copies'
export const SORTS: { id: FileSort; label: string }[] = [
  { id: 'recent', label: 'Latest first' },
  { id: 'size', label: 'Largest first' },
  { id: 'copies', label: 'Sent most often' },
]

/** What the address holds. */
export interface FilesState {
  root: FileRoot
  /** One item for each level of the directory, as the server takes it. Empty is the root of the hierarchy. */
  path: string[]
  /** The scope: a search in the search language that narrows the tree and the files. */
  fq: string
  /** The SHA-256 of the file that is open in the preview. */
  file: string
  /** Include the files of the subfolders. */
  recursive: boolean
}

export const blankState = (): FilesState => ({ root: 'label', path: [], fq: '', file: '', recursive: false })

/** The address's query, as the router gives it. */
export type RouteQuery = Record<string, string | null | (string | null)[] | undefined>

const list = (v: RouteQuery[string]): string[] => (Array.isArray(v) ? v : v == null ? [] : [v]).filter((x): x is string => typeof x === 'string')
const one = (v: RouteQuery[string]): string => list(v)[0] ?? ''

/** Reads the state from the address. Anything that is not a state is the default, so a link that has gone bad still opens something. */
export function readState(q: RouteQuery): FilesState {
  const root = one(q.root)
  return {
    root: (ROOT_IDS as readonly string[]).includes(root) ? (root as FileRoot) : 'label',
    path: list(q.path).filter((p) => p !== '').slice(0, 12),
    fq: one(q.fq),
    file: /^[0-9a-f]{64}$/.test(one(q.file)) ? one(q.file) : '',
    recursive: one(q.recursive) === '1',
  }
}

/** The keys of the address that are the state. The rest of the address (the mail's folder and message, help) is not ours. */
export const STATE_KEYS = ['root', 'path', 'fq', 'file', 'recursive'] as const

/** Writes the state as a query, with every default left out. A path is one repeated parameter for each level, like the API's. */
export function writeState(s: FilesState): Record<(typeof STATE_KEYS)[number], string | string[] | undefined> {
  return {
    root: s.root,
    path: s.path.length ? [...s.path] : undefined,
    fq: s.fq.trim() || undefined,
    file: s.file || undefined,
    recursive: s.recursive ? '1' : undefined,
  }
}

export const sameState = (a: FilesState, b: FilesState): boolean =>
  a.root === b.root && a.fq.trim() === b.fq.trim() && a.file === b.file && a.recursive === b.recursive && a.path.length === b.path.length && a.path.every((p, i) => p === b.path[i])

/** A directory's key in a table. Names are matched without regard to case by the server, so the key is too. */
export const pathKey = (path: readonly string[]): string => path.map((p) => p.toLowerCase()).join('\u001f')

/** Every directory on the way to a path, the root first: [], [a], [a, b]. */
export const prefixes = (path: readonly string[]): string[][] => path.map((_, i) => path.slice(0, i + 1))

const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']

/** The name of a directory as a person reads it: a sender's name, a month in words, a kind of file in plural. */
export function dirLabel(root: FileRoot, dir: Pick<FileDir, 'name' | 'title' | 'path' | 'pseudo'>): string {
  if (dir.title) return dir.title
  if (root === 'date' && dir.path.length === 2 && /^(0[1-9]|1[0-2])$/.test(dir.name)) return `${MONTHS[Number(dir.name) - 1]} (${dir.name})`
  if (root === 'type') {
    if (dir.path.length === 1) return KIND_LABELS[dir.name] ?? dir.name
    return dir.name.startsWith('(') ? dir.name : `.${dir.name}`
  }
  return dir.name
}

/** A path in words, for the breadcrumb and for what is announced: "Clients / Acme". */
export function pathText(root: FileRoot, path: readonly string[], titles: (p: string[]) => string | undefined = () => undefined): string {
  if (!path.length) return rootLabel(root)
  return path
    .map((name, i) => {
      const at = path.slice(0, i + 1)
      return dirLabel(root, { name, title: titles(at) ?? '', path: at, pseudo: false })
    })
    .join(' / ')
}

/**
 * The search that selects the messages of a directory, for a bulk action or an export: the scope, the directory's own search, and
 * has:attachment (the directory's search picks the messages with or without files). Null when the directory cannot be written as a
 * search. The scope is grouped, so that an OR in it stays one operand.
 */
export function directoryQuery(scope: string, dir: Pick<FileDir, 'query'> | null): string | null {
  if (dir && !dir.query) return null
  const parts = [scope.trim() ? `(${scope.trim()})` : '', dir?.query ?? '', 'has:attachment'].filter(Boolean)
  return parts.join(' ')
}

/** The messages that carry some files, once each, by their id in the index: the selection of "these files". */
export function fileIds(items: readonly Pick<FileEntry, 'latest'>[]): number[] {
  return [...new Set(items.map((i) => i.latest.id))]
}

/** "37 files", "1 file". */
export const filesText = (n: number): string => `${n.toLocaleString('en')} ${n === 1 ? 'file' : 'files'}`
