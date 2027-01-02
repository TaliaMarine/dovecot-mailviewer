import { computed, ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import { problemOf, type Problem } from '@/api/problems'
import { buildRows } from '@/files/treeKeys'
import * as pick from '@/files/selection'
import {
  blankState, directoryQuery, fileIds, filesText, pathKey, pathText, prefixes, sameState, type FileDir, type FileEntry, type FileRoot, type FileSort, type FilesState,
} from '@/files/state'
import type { QueryChip } from './useSearch'
import type { ShelfMessage } from './useShelf'
import type { Selection } from './useTags'

type Api = ReturnType<typeof createApi>

/** The children of one directory, as far as they are known. */
export interface TreeNode {
  path: string[]
  dirs: FileDir[]
  loading: boolean
  loaded: boolean
  /** The counts are for the scope and the directories that the scope left empty are in the list too. False when that second question failed. */
  complete: boolean
  error: Problem | null
}

/** What "these" is for the bulk actions: the files that are selected, or the whole directory. */
export type BulkTarget =
  | { ok: true; label: string; selection: Selection; what: string; approximate: boolean }
  | { ok: false; reason: string }

/** The pages are this long. */
export const PAGE = 50
/** Looking for the open file in the pages that are not read yet stops after this many. */
const FIND_PAGES = 8

/**
 * Merges the children of a directory for the scope on screen with the children it has with no scope: a directory that the scope left
 * empty is kept, with no files, so that the tree stays whole and the person sees where the files went.
 */
export function mergeDirs(scoped: readonly FileDir[], all: readonly FileDir[] | undefined): FileDir[] {
  if (!all) return [...scoped]
  const by = (d: FileDir) => d.name.toLowerCase()
  const inScope = new Map(scoped.map((d) => [by(d), d]))
  const out = all.map((a) => {
    const s = inScope.get(by(a))
    return s ? { ...s, has_children: s.has_children || a.has_children } : { ...a, files: 0, messages: 0 }
  })
  const known = new Set(all.map(by))
  for (const s of scoped) if (!known.has(by(s))) out.push(s)
  return out
}

/**
 * The Files place (docs/spec/15): a virtual file system over the attachments. The tree is read one level at a time, the files of the open
 * directory a page at a time, and both are scoped by the same search, planned by the server like any search. Nothing here writes: labels
 * are put on through the same staged bulk actions as everywhere, and the server asks the mail server for nothing it does not need.
 */
export function useFiles(client: Api = defaultApi) {
  const state = ref<FilesState>(blankState())
  const sort = ref<FileSort>('recent')

  // ---- the tree ----
  const nodes = ref<Record<string, TreeNode>>({})
  const expanded = ref<Set<string>>(new Set())
  let treeGen = 0
  /** Said when a directory of the address is gone and the nearest one that exists was opened instead. */
  const notice = ref('')

  // ---- the files of the open directory ----
  const items = ref<FileEntry[]>([])
  const total = ref(0)
  const pending = ref(0)
  const next = ref('')
  const loading = ref(false)
  const loadedOnce = ref(false)
  const error = ref<Problem | null>(null)
  let filesTicket = 0
  /** The file that the preview shows, kept when a new scope or page no longer lists it. */
  const pinned = ref<FileEntry | null>(null)
  const openMissing = ref(false)

  // ---- the scope ----
  const chips = ref<QueryChip[]>([])
  let chipTicket = 0

  // ---- choosing ----
  const picked = ref<pick.Picked>(pick.none())
  const focusSha = ref('')

  // ---- the messages that carried one file ----
  const carriers = ref<ShelfMessage[]>([])
  const carriersOf = ref('')
  const carriersError = ref<Problem | null>(null)
  let carrierTicket = 0

  const scope = () => state.value.fq.trim()
  const effectiveRecursive = () => state.value.recursive || state.value.path.length === 0

  // ---------------------------------------------------------------------------------------------------- the tree

  const setNode = (key: string, node: TreeNode) => {
    nodes.value = { ...nodes.value, [key]: node }
  }
  const setExpanded = (keys: Iterable<string>) => {
    expanded.value = new Set(keys)
  }

  async function loadChildren(path: string[]): Promise<void> {
    const gen = treeGen
    const key = pathKey(path)
    const root = state.value.root
    const q = scope()
    const before = nodes.value[key]
    setNode(key, { path, dirs: before?.dirs ?? [], loading: true, loaded: before?.loaded ?? false, complete: before?.complete ?? false, error: null })
    const ask = (query: string) => client.GET('/files/dirs', { params: { query: { root, path, q: query || undefined } } })
    try {
      const [scoped, all] = await Promise.all([ask(q), q ? ask('') : Promise.resolve(null)])
      if (gen !== treeGen) return
      const now = nodes.value[key]
      if (!scoped.data) {
        setNode(key, { path, dirs: now?.dirs ?? [], loading: false, loaded: now?.loaded ?? false, complete: false, error: problemOf(scoped.error, scoped.response) })
        return
      }
      setNode(key, { path, dirs: mergeDirs(scoped.data.dirs, all?.data?.dirs), loading: false, loaded: true, complete: !q || !!all?.data, error: null })
    } catch {
      if (gen !== treeGen) return
      const now = nodes.value[key]
      setNode(key, { path, dirs: now?.dirs ?? [], loading: false, loaded: now?.loaded ?? false, complete: false, error: { slug: 'network', status: 0, detail: '' } })
    }
  }

  const ensureLoaded = (path: string[]) => {
    const n = nodes.value[pathKey(path)]
    return n?.loaded || n?.loading ? Promise.resolve() : loadChildren(path)
  }

  /** Reads the children of the root and of every open directory again, with the counts of the scope now. */
  async function reloadTree(): Promise<void> {
    const paths = [[] as string[], ...Object.values(nodes.value).filter((n) => n.path.length && expanded.value.has(pathKey(n.path))).map((n) => n.path)]
    await Promise.all(paths.map(loadChildren))
  }

  /** Opens or closes a directory of the tree. */
  async function toggleDir(path: string[], open?: boolean): Promise<void> {
    const key = pathKey(path)
    const next = new Set(expanded.value)
    const want = open ?? !next.has(key)
    if (want) next.add(key)
    else next.delete(key)
    setExpanded(next)
    if (want) await ensureLoaded(path)
  }

  /** The open directory's own entry, from its parent's children. */
  const currentDir = computed<FileDir | null>(() => {
    const p = state.value.path
    if (!p.length) return null
    const kids = nodes.value[pathKey(p.slice(0, -1))]?.dirs ?? []
    return kids.find((d) => d.name.toLowerCase() === p[p.length - 1]!.toLowerCase()) ?? null
  })
  /** The directories in the open directory. */
  const children = computed<FileDir[]>(() => nodes.value[pathKey(state.value.path)]?.dirs ?? [])
  const rows = computed(() => buildRows((k) => nodes.value[k]?.dirs, expanded.value))
  const treeLoading = computed(() => Object.values(nodes.value).some((n) => n.loading))
  const rootLoaded = computed(() => !!nodes.value['']?.loaded)
  const treeError = computed(() => nodes.value['']?.error ?? null)
  const titleOf = (path: string[]): string | undefined => {
    const kids = nodes.value[pathKey(path.slice(0, -1))]?.dirs
    return kids?.find((d) => d.name.toLowerCase() === path[path.length - 1]?.toLowerCase())?.title || undefined
  }
  const where = computed(() => pathText(state.value.root, state.value.path, titleOf))

  /**
   * After the tree is known: a path that has a part that is not there (a label that was renamed, a link that has gone old) is cut to
   * the nearest directory that exists, and the person is told. Only directories whose children were read in full are trusted.
   */
  function settlePath(): boolean {
    const path = state.value.path
    for (let i = 0; i < path.length; i++) {
      const parent = nodes.value[pathKey(path.slice(0, i))]
      if (!parent?.loaded || !parent.complete) return false
      if (!parent.dirs.some((d) => d.name.toLowerCase() === path[i]!.toLowerCase())) {
        const gone = pathText(state.value.root, path.slice(0, i + 1))
        notice.value = `${gone} is not there any more, so the nearest directory is open.`
        state.value = { ...state.value, path: path.slice(0, i), file: '' }
        return true
      }
    }
    return false
  }

  // ---------------------------------------------------------------------------------------------------- the files

  const params = (cursor?: string) => ({
    root: state.value.root,
    path: state.value.path,
    recursive: effectiveRecursive() || undefined,
    q: scope() || undefined,
    sort: sort.value,
    limit: PAGE,
    cursor,
  })

  async function fetchPage(cursor?: string): Promise<boolean> {
    const t = ++filesTicket
    loading.value = true
    if (!cursor) error.value = null
    try {
      const res = await client.GET('/files', { params: { query: params(cursor) } })
      if (t !== filesTicket) return false
      if (!res.data) {
        error.value = problemOf(res.error, res.response)
        if (!cursor) {
          items.value = []
          total.value = 0
          next.value = ''
        }
        return false
      }
      const d = res.data
      items.value = cursor ? [...items.value, ...d.items] : d.items
      total.value = d.total
      pending.value = d.pending
      next.value = d.next_cursor ?? ''
      loadedOnce.value = true
      return true
    } catch {
      if (t === filesTicket) error.value = { slug: 'network', status: 0, detail: '' }
      return false
    } finally {
      if (t === filesTicket) loading.value = false
    }
  }

  /** Reads the first page of the open directory again. If the open file is not on it, the next pages are read until it is found. */
  async function loadFiles(): Promise<void> {
    if (!(await fetchPage())) return
    picked.value = pick.keepListed(picked.value, items.value.map((i) => i.sha256))
    await findOpen()
  }

  async function findOpen(): Promise<void> {
    openMissing.value = false
    const sha = state.value.file
    if (!sha) return
    for (let i = 0; i < FIND_PAGES; i++) {
      const hit = items.value.find((x) => x.sha256 === sha)
      if (hit) {
        pinned.value = hit
        return
      }
      if (!next.value) break
      if (!(await fetchPage(next.value))) return // a newer question has taken over, or this one failed
    }
    const hit = items.value.find((x) => x.sha256 === sha)
    if (hit) pinned.value = hit
    else if (pinned.value?.sha256 !== sha) openMissing.value = true
  }

  /** Adds the next page. */
  async function more(): Promise<void> {
    if (next.value && !loading.value) await fetchPage(next.value)
  }

  /** The file that is open: in the list, or the one that was when the list changed. */
  const open = computed<FileEntry | null>(() => {
    const sha = state.value.file
    if (!sha) return null
    return items.value.find((i) => i.sha256 === sha) ?? (pinned.value?.sha256 === sha ? pinned.value : null)
  })

  async function loadChips(): Promise<void> {
    const t = ++chipTicket
    const q = scope()
    if (!q) {
      chips.value = []
      return
    }
    try {
      const r = await client.GET('/search/parse', { params: { query: { q } } })
      if (t === chipTicket) chips.value = r.data?.chips ?? []
    } catch {
      if (t === chipTicket) chips.value = []
    }
  }

  // ---------------------------------------------------------------------------------------------------- moving about

  /**
   * Changes the state (the directory, the root, the scope, the open file) and reads what that needs: a new root or scope reads the tree
   * again, a new directory reads its files, and a new open file reads nothing.
   */
  async function go(change: Partial<FilesState>): Promise<void> {
    const prev = state.value
    const next: FilesState = { ...prev, ...change }
    const rootChanged = next.root !== prev.root
    if (rootChanged && change.path === undefined) next.path = []
    if (rootChanged && change.file === undefined) next.file = ''
    if (sameState(prev, next)) return
    const fqChanged = next.fq.trim() !== prev.fq.trim()
    const pathChanged = next.path.length !== prev.path.length || next.path.some((p, i) => p !== prev.path[i])
    const recursiveChanged = next.recursive !== prev.recursive
    state.value = next
    notice.value = ''
    if (rootChanged || pathChanged) {
      picked.value = pick.none()
      focusSha.value = ''
      if (pathChanged && change.file === undefined) state.value = { ...state.value, file: '' }
    }
    const tasks: Promise<unknown>[] = []
    if (rootChanged) {
      treeGen++
      nodes.value = {}
      setExpanded(prefixes(next.path).map(pathKey))
      tasks.push(loadChildren([]), ...prefixes(next.path).map(loadChildren))
    } else if (fqChanged) {
      treeGen++
      setExpanded([...expanded.value, ...prefixes(next.path).map(pathKey)])
      tasks.push(reloadTree().then(() => Promise.all(prefixes(state.value.path).map(ensureLoaded))))
    } else if (pathChanged) {
      setExpanded([...expanded.value, ...prefixes(next.path).map(pathKey)])
      tasks.push(ensureLoaded([]), ...prefixes(next.path).map(ensureLoaded))
    }
    if (fqChanged) tasks.push(loadChips())
    if (rootChanged || fqChanged || pathChanged || recursiveChanged) tasks.push(loadFiles())
    await Promise.all(tasks)
    if ((rootChanged || fqChanged || pathChanged) && settlePath()) await loadFiles()
  }

  /** Opens the page from what the address says, as on a fresh load or on Back. */
  async function init(s: FilesState): Promise<void> {
    treeGen++
    nodes.value = {}
    setExpanded(prefixes(s.path).map(pathKey))
    state.value = { ...s }
    notice.value = ''
    picked.value = pick.none()
    focusSha.value = ''
    pinned.value = null
    const tasks = [loadChildren([]), ...prefixes(s.path).map(loadChildren), loadFiles(), loadChips()]
    await Promise.all(tasks)
    if (settlePath()) await loadFiles()
  }

  /** Reads the tree and the files again (after a label changed, the tree is not what it was). */
  async function refresh(): Promise<void> {
    treeGen++
    await Promise.all([reloadTree(), loadFiles()])
    if (settlePath()) await loadFiles()
  }

  async function setSort(value: FileSort): Promise<void> {
    if (sort.value === value) return
    sort.value = value
    await loadFiles()
  }

  /** Opens a file in the preview, or closes the preview. */
  function openFile(entry: FileEntry | null): void {
    pinned.value = entry
    openMissing.value = false
    state.value = { ...state.value, file: entry?.sha256 ?? '' }
  }

  // ---------------------------------------------------------------------------------------------------- choosing files

  const order = () => items.value.map((i) => i.sha256)
  const choose = (sha: string, mods: { shift?: boolean; ctrl?: boolean } = {}) => {
    picked.value = pick.click(order(), picked.value, sha, mods)
    focusSha.value = sha
  }
  const toggleChosen = (sha: string) => {
    picked.value = pick.toggle(picked.value, sha)
    focusSha.value = sha
  }
  const clearChosen = () => {
    picked.value = pick.none()
  }
  const chooseAll = () => {
    picked.value = { selected: new Set(items.value.map((i) => i.sha256)), anchor: items.value[0]?.sha256 ?? null }
  }
  const setFocus = (sha: string) => {
    focusSha.value = sha
  }
  const chosenItems = computed(() => items.value.filter((i) => picked.value.selected.has(i.sha256)))

  /**
   * What the bulk actions act on. Files that are chosen are their newest messages, by id; with no files chosen it is the open directory,
   * as a search: the scope, the directory's own search, and has:attachment. The root itself is only offered with a scope, so that
   * nothing is done to the whole archive by accident.
   */
  const bulk = computed<BulkTarget>(() => {
    const chosen = chosenItems.value
    if (chosen.length) {
      const ids = fileIds(chosen)
      return {
        ok: true,
        selection: { ids },
        approximate: false,
        what: `${filesText(chosen.length)} chosen`,
        label: `the ${ids.length === 1 ? 'message' : `${ids.length} messages`} that carried the ${chosen.length === 1 ? 'file' : `${chosen.length} files`} you chose`,
      }
    }
    const dir = currentDir.value
    const at = where.value
    if (state.value.path.length === 0) {
      if (!scope()) return { ok: false, reason: 'Open a directory, or narrow the scope, to label or export what it holds. The whole root is not offered by itself.' }
      return { ok: true, selection: { query: directoryQuery(scope(), null)! }, approximate: state.value.root === 'type', what: `every file in the scope`, label: `the messages that carry files in the scope “${scope()}”` }
    }
    if (!dir) return { ok: false, reason: 'The directory is still being read.' }
    const q = directoryQuery(scope(), dir)
    if (q === null) return { ok: false, reason: 'This directory cannot be written as a search, so it cannot be labelled or exported as a whole. Choose files instead.' }
    return {
      ok: true,
      selection: { query: q },
      approximate: !dir.query_exact,
      what: `all ${filesText(dir.files)} of ${at}${dir.has_children ? ' and below' : ''}`,
      label: `the messages that carry the files of ${at}${dir.has_children ? ' and below' : ''}`,
    }
  })

  // ---------------------------------------------------------------------------------------------------- one file's messages

  async function openCarriers(sha: string): Promise<void> {
    const t = ++carrierTicket
    carriersOf.value = sha
    carriers.value = []
    carriersError.value = null
    try {
      const res = await client.GET('/attachments/{sha}/messages', { params: { path: { sha }, query: { limit: 200 } } })
      if (t !== carrierTicket) return
      if (!res.data) {
        carriersError.value = problemOf(res.error, res.response)
        return
      }
      carriers.value = res.data.messages
    } catch {
      if (t === carrierTicket) carriersError.value = { slug: 'network', status: 0, detail: '' }
    }
  }
  function closeCarriers() {
    carrierTicket++
    carriersOf.value = ''
    carriers.value = []
    carriersError.value = null
  }

  /** What is said aloud when the list changes: "12 files in Clients / Acme". */
  const announcement = computed(() => (loadedOnce.value && !loading.value && !error.value ? `${filesText(total.value)} in ${where.value}` : ''))

  return {
    state, sort, nodes, expanded, notice, items, total, pending, next, loading, loadedOnce, error, pinned, openMissing, chips, picked, focusSha, carriers, carriersOf, carriersError,
    currentDir, children, rows, treeLoading, rootLoaded, treeError, where, open, bulk, chosenItems, announcement, titleOf,
    go, init, refresh, loadChildren, toggleDir, loadFiles, more, setSort, openFile, choose, toggleChosen, clearChosen, chooseAll, setFocus, openCarriers, closeCarriers,
  }
}

export type Files = ReturnType<typeof useFiles>
export type { FileRoot }
