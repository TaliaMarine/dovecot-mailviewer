<script setup lang="ts">
// The real mail screen (P1): folders, the open folder newest first, and the open message, all read live from the
// user's Dovecot mailbox. Search, lenses, tags and the timeline arrive with the index (P2).
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { useRoute, useRouter } from 'vue-router'
import { useStorage } from '@vueuse/core'
import { mdiFormatAlignJustify, mdiFormatListText, mdiHelpCircleOutline, mdiMenu, mdiThemeLightDark, mdiWeatherNight, mdiWhiteBalanceSunny, mdiRefresh } from '@mdi/js'
import FrkMessageList from '@/components/frk/FrkMessageList.vue'
import FrkResizer from '@/components/frk/FrkResizer.vue'
import FrkUserMenu from '@/components/frk/FrkUserMenu.vue'
import LiveFacetRail from '@/components/frk/LiveFacetRail.vue'
import LiveLensDialog from '@/components/frk/LiveLensDialog.vue'
import LiveLensList from '@/components/frk/LiveLensList.vue'
import LiveCorrespondents from '@/components/frk/LiveCorrespondents.vue'
import LiveFiles from '@/components/frk/LiveFiles.vue'
import LiveShelf from '@/components/frk/LiveShelf.vue'
import LiveViewNav, { type Place } from '@/components/frk/LiveViewNav.vue'
import LiveHelp from '@/components/frk/LiveHelp.vue'
import { SEARCH_ERRORS_ANCHOR } from '@/help/pages'
import LiveExportDialog from '@/components/frk/LiveExportDialog.vue'
import LiveExportList from '@/components/frk/LiveExportList.vue'
import LiveNote from '@/components/frk/LiveNote.vue'
import LiveBundleInfo from '@/components/frk/LiveBundleInfo.vue'
import LiveBundleList from '@/components/frk/LiveBundleList.vue'
import LiveAutoRules from '@/components/frk/LiveAutoRules.vue'
import LiveCaseDialog from '@/components/frk/LiveCaseDialog.vue'
import LiveCaseList from '@/components/frk/LiveCaseList.vue'
import LiveCaseTimeline from '@/components/frk/LiveCaseTimeline.vue'
import LiveConnections from '@/components/frk/LiveConnections.vue'
import LivePalette from '@/components/frk/LivePalette.vue'
import LiveTagDialog from '@/components/frk/LiveTagDialog.vue'
import LiveTagManager from '@/components/frk/LiveTagManager.vue'
import LiveTagList from '@/components/frk/LiveTagList.vue'
import LiveReader from '@/components/frk/LiveReader.vue'
import LiveRuleDialog from '@/components/frk/LiveRuleDialog.vue'
import LiveQueryChips from '@/components/frk/LiveQueryChips.vue'
import LiveScrubber from '@/components/frk/LiveScrubber.vue'
import LiveSearchBox from '@/components/frk/LiveSearchBox.vue'
import LiveSidebar from '@/components/frk/LiveSidebar.vue'
import { useBoxSize } from '@/composables/useBoxSize'
import { useLiveMail, type LiveRow } from '@/composables/useLiveMail'
import { useIgnore } from '@/composables/useIgnore'
import { useLenses, type Lens, type LensTemplate } from '@/composables/useLenses'
import { useExports, type Export } from '@/composables/useExports'
import { useCases, caseQuery, type Case, type CaseBatch } from '@/composables/useCases'
import { useAutoRules } from '@/composables/useAutoRules'
import { tagQuery, useTags, type Batch, type Tag } from '@/composables/useTags'
import { bundleQuery, useBundles } from '@/composables/useBundles'
import { useSearch } from '@/composables/useSearch'
import type { QueryChip, SearchGroup } from '@/composables/useSearch'
import { api } from '@/api/client'
import { createSuggester } from '@/search/suggest'
import { hasTerm, monthOf, quoteValue, toggleField } from '@/search/terms'
import { describe } from '@/api/problems'
import { useThemeMode } from '@/theme/useThemeMode'

const route = useRoute()
const router = useRouter()
const { smAndDown } = useDisplay()
const { mode, cycle } = useThemeMode()
const mail = useLiveMail()
const search = useSearch()
// Top-level refs, so the template unwraps them.
const searchText = search.text
const searchActive = search.active
const searchBox = ref<InstanceType<typeof LiveSearchBox>>()
const ig = useIgnore()
const lensState = useLenses()
const tagState = useTags()
const bundleState = useBundles()
const exportState = useExports()
const caseState = useCases()
const ruleState = useAutoRules()
// Top-level refs, so the template unwraps them.
const lensList = lensState.lenses
const suggestForBox = createSuggester(api, () => lensState.lenses.value.map((l) => l.name))
const lensTemplates = lensState.templates
const lensDialog = ref<InstanceType<typeof LiveLensDialog>>()
const tagDialog = ref<InstanceType<typeof LiveTagDialog>>()
const tagManager = ref<InstanceType<typeof LiveTagManager>>()
const exportDialog = ref<InstanceType<typeof LiveExportDialog>>()
const caseDialog = ref<InstanceType<typeof LiveCaseDialog>>()
const caseTimeline = ref<InstanceType<typeof LiveCaseTimeline>>()
const autoRules = ref<InstanceType<typeof LiveAutoRules>>()
const connections = ref<InstanceType<typeof LiveConnections>>()
const palette = ref<InstanceType<typeof LivePalette>>()
const help = ref<InstanceType<typeof LiveHelp>>()
const filesPlace = ref<InstanceType<typeof LiveFiles>>()
const tagNote = ref<{ text: string; id: number | null } | null>(null)
let lensTimer = 0
const ruleDialog = ref<InstanceType<typeof LiveRuleDialog>>()
/** What the last rule change did, in words, for the person to read. */
const ruleNote = ref('')
/**
 * The messages the server says are hidden (06 §8): the ones in the open folder, and the ones the Ignored view shows.
 * The folder list drops them, so a hidden message does not appear there; nothing says so (IGN-4).
 */
const hiddenIds = shallowRef<Set<string>>(new Set())
/** Why each hidden hit is hidden, from the Ignored view. */
const hiddenWhy = shallowRef<Map<string, string>>(new Map())
/** How many messages of the open folder are hidden, so that the count matches the list. */
const hiddenInFolder = ref(0)

const density = useStorage<'comfortable' | 'compact'>('frk.density', 'comfortable')
const sidebarWidth = useStorage('frk.w.sidebar', 272)
const listWidth = useStorage('frk.w.list', 520)
const sidebarOpen = useStorage('frk.sidebar.open', true)
const sidebarOverlay = ref(false)
const readerOpen = ref(false) // full-screen reader on phones

/** Which place the main area shows: the mail, the people in it, its attachments, or its files as a tree. It lives in the address (`v`). */
const view = ref<Place>(route.query.v === 'people' || route.query.v === 'shelf' || route.query.v === 'files' ? route.query.v : 'mail')
async function openPlace(p: Place) {
  view.value = p
  sidebarOverlay.value = false
  await router.replace({ query: { ...route.query, v: p === 'mail' ? undefined : p } })
}
/** A search asked for from the people or the shelf: go to the mail and run it. */
async function searchFrom(q: string) {
  await openPlace('mail')
  await facet(() => search.run(q))
}
/** Open a message that the shelf pointed at, in the mail. */
async function jumpTo(id: string) {
  await openPlace('mail')
  await choose(id, true)
}

const mainEl = ref<HTMLElement>()
const { width: mainW } = useBoxSize(mainEl)
const listMax = computed(() => Math.max(420, mainW.value - 480 - 1))
const showSidebar = computed(() => !smAndDown.value && sidebarOpen.value)
const themeIcon = computed(() => (mode.value === 'system' ? mdiThemeLightDark : mode.value === 'light' ? mdiWhiteBalanceSunny : mdiWeatherNight))
const now = Date.now()

// The open folder and message live in the URL, so reload and back/forward restore them (12 §9).
function pushState() {
  void router.replace({ query: { ...route.query, f: mail.folder.value || undefined, m: mail.selectedId.value || undefined, q: search.query.value || undefined, g: search.group.value === 'messages' ? undefined : search.group.value } })
}

// Searching: the box runs the query on Enter; the facets and the timeline edit the query and run it again.
// The address is written as the query is set, not when the results arrive, so that a reload at any moment keeps it.
async function runSearch() {
  view.value = 'mail'
  const running = search.submit()
  pushState()
  await running
  if (search.active.value) void search.refreshIndexing()
}
async function clearSearch() {
  const running = search.clear()
  pushState()
  await running
  searchBox.value?.focus()
}
async function facet(edit: () => Promise<void>) {
  view.value = 'mail'
  const running = edit()
  pushState()
  await running
}
const searchError = computed(() => {
  const e = search.error.value
  if (!e) return null
  return e.status === 400 ? e.detail || 'That search could not be read.' : describe(e)
})
const chosenMonth = computed(() => monthOf(search.query.value))
const ignoredView = computed(() => hasTerm(search.query.value, 'in', 'ignored') || hasTerm(search.query.value, 'is', 'ignored'))
const folderRows = computed<LiveRow[]>(() => mail.rows.value.filter((r) => !hiddenIds.value.has(String(r.id))))
// What the message list shows: the search hits while a search is on, else the open folder without its hidden mail.
const listRows = computed<LiveRow[]>(() => (searchActive.value ? search.hits.value : folderRows.value))
const readerHidden = computed(() => !!mail.selectedId.value && hiddenIds.value.has(mail.selectedId.value))
const readerHiddenBy = computed(() => (mail.selectedId.value ? hiddenWhy.value.get(mail.selectedId.value) : undefined))

/** Asks the server which messages of the open folder are hidden. It never fails the folder: nothing is hidden then. */
async function refreshHidden() {
  const folder = mail.folder.value
  if (!folder) {
    hiddenIds.value = new Set()
    hiddenInFolder.value = 0
    return
  }
  const q = `in:ignored in:${quoteValue(folder)}`
  try {
    const [hits, count] = await Promise.all([
      api.GET('/search', { params: { query: { q, limit: 200 } } }),
      api.GET('/search/facets', { params: { query: { q } } }),
    ])
    if (hits.data) hiddenIds.value = new Set(hits.data.hits.map((h) => h.message_id))
    if (count.data) hiddenInFolder.value = count.data.total
  } catch {
    hiddenIds.value = new Set()
    hiddenInFolder.value = 0
  }
}

// When a search comes back, the hidden hits it shows are known to be hidden, with the reason for each.
watch(search.hits, () => {
  if (!ignoredView.value) return
  const ids = new Set(hiddenIds.value)
  const why = new Map<string, string>()
  for (const h of search.hits.value) {
    ids.add(String(h.id))
    if (h.hiddenBy) why.set(String(h.id), h.hiddenBy)
  }
  hiddenIds.value = ids
  hiddenWhy.value = why
})

/** After a change to what is hidden: the folder and any search are read again. */
async function afterHiddenChange() {
  void lensState.load() // what is hidden is not in a lens's count
  await refreshHidden()
  if (searchActive.value) await search.run(search.query.value)
}

async function ignoreOpen() {
  const id = mail.selectedId.value
  if (id && (await ig.ignoreMessage(id))) await afterHiddenChange()
}

async function showOpen() {
  const id = mail.selectedId.value
  if (!id) return
  const res = await ig.restoreMessage(id)
  if (res) await afterHiddenChange()
}

async function deleteRule(id: number) {
  const d = await ig.deleteRule(id)
  if (d) ruleNote.value = `Rule deleted. Hidden mail went from ${fmtCount(d.hidden_before)} to ${fmtCount(d.hidden_after)}.`
  await afterHiddenChange()
}

async function ruleMade() {
  ruleNote.value = 'Rule made. Its mail is hidden now.'
  await afterHiddenChange()
}

const fmtCount = (n: number) => n.toLocaleString('en')

/** Opens a lens: its query goes in the search box and runs, and the lens is noted as looked at (so "new" starts again). */
async function openLens(l: Lens) {
  view.value = 'mail'
  sidebarOverlay.value = false
  const running = search.run(l.query)
  pushState()
  await running
  if (search.active.value) void search.refreshIndexing()
  void lensState.viewed(l.id)
}

async function removeLens(l: Lens) {
  await lensState.remove(l.id)
}

async function addTemplate(t: LensTemplate) {
  await lensState.create(t.name, t.query)
}

/** The conversation of the open message, when the search that showed it knew it. */
const readerThread = computed(() => search.hits.value.find((h) => h.id === mail.selectedId.value)?.threadId)
/** The search hit the open message came from: it knows the message's id in the index and its tags. */
const readerHit = computed(() => search.hits.value.find((h) => h.id === mail.selectedId.value))
const readerContentId = computed(() => readerHit.value?.contentId)
const readerTags = computed(() => readerHit.value?.tags)

function tagResults() {
  const n = search.total.value
  tagDialog.value?.show({ label: `the ${fmtCount(n)} ${n === 1 ? 'message' : 'messages'} that match this search`, selection: { query: search.query.value } })
}
function exportResults() {
  const n = search.total.value
  exportDialog.value?.show({ label: `the ${fmtCount(n)} ${n === 1 ? 'message' : 'messages'} that match this search`, selection: { query: search.query.value } })
}
function exportStarted() {
  sidebarOpen.value = true // the export is in the sidebar, where its progress shows
}
async function removeExport(x: Export) {
  await exportState.remove(x.id)
}

function tagOpen() {
  const id = readerContentId.value
  if (id) tagDialog.value?.show({ label: 'this message', selection: { ids: [id] } })
}
let tagNoteTimer = 0
async function tagged(b: Batch | CaseBatch) {
  const n = fmtCount(b.changed)
  const msgs = b.changed === 1 ? 'message' : 'messages'
  const what =
    b.kind === 'tag.add' ? `Tagged ${n} ${msgs} “${b.tag}”.`
    : b.kind === 'tag.remove' ? `Took “${b.tag}” off ${n} ${msgs}.`
    : b.kind === 'case.add' ? `Put ${n} ${msgs} in the case “${b.case}”.`
    : `Took ${n} ${msgs} out of the case “${b.case}”.`
  tagNote.value = { text: b.drift ? `${what} ${fmtCount(Math.abs(b.drift))} ${b.drift > 0 ? 'more' : 'fewer'} matched than the preview said.` : what, id: b.id }
  window.clearTimeout(tagNoteTimer)
  tagNoteTimer = window.setTimeout(() => (tagNote.value = null), 30_000) // the undo stays possible for 24 hours in the API; the offer is for the next half minute
  void filesPlace.value?.refresh() // the label tree of the Files place is not what it was
  if (searchActive.value) await search.run(search.query.value)
}
async function undoTag() {
  const id = tagNote.value?.id
  if (!id) return
  const back = await tagState.undo(id)
  tagNote.value = back ? { text: 'Undone.', id: null } : null
  if (back) void filesPlace.value?.refresh()
  if (back && searchActive.value) await search.run(search.query.value)
}
/** Tags were renamed, recoloured or deleted: the results and the lists show them as they are now. */
async function tagsChanged() {
  await tagState.load()
  if (searchActive.value) await search.run(search.query.value)
}
/** A note was written or taken away: the rows of the results show a note mark, so they are read again. */
async function noteChanged() {
  if (searchActive.value) await search.run(search.query.value)
}
function caseResults() {
  const n = search.total.value
  caseDialog.value?.show({ label: `the ${fmtCount(n)} ${n === 1 ? 'message' : 'messages'} that match this search`, selection: { query: search.query.value } })
}
function caseOpen() {
  const id = readerContentId.value
  if (id) caseDialog.value?.show({ label: 'this message', selection: { ids: [id] } })
}
function openCase(c: Case) {
  return facet(() => search.run(caseQuery(c.name)))
}
/** A case or a rule changed: the lists and the results show it as it is now. */
async function organizeChanged() {
  void caseState.load()
  void tagState.load()
  if (searchActive.value) await search.run(search.query.value)
}
function exportQuery(query: string, count: number) {
  exportDialog.value?.show({ label: `the ${fmtCount(count)} ${count === 1 ? 'message' : 'messages'} of this case`, selection: { query } })
}
/** What the palette's commands do: the same as the buttons they stand for. */
function paletteCommand(id: string) {
  const has = searchActive.value && !ignoredView.value && search.hits.value.length > 0
  switch (id) {
    case 'tag':
      if (has) tagResults()
      break
    case 'case':
      if (has) caseResults()
      break
    case 'export':
      if (has) exportResults()
      break
    case 'rule':
      autoRules.value?.show(search.query.value)
      break
    case 'rules':
      autoRules.value?.show()
      break
    case 'tags':
      tagManager.value?.show()
      break
    case 'lens':
      if (searchActive.value && search.query.value) lensDialog.value?.show(search.query.value)
      break
  }
}
/** Opens the palette, and reads the tags and cases again: some may have been made elsewhere (by an agent, say) since the page loaded. */
function openPalette() {
  palette.value?.show()
  void tagState.load()
  void caseState.load()
}
function openTag(t: Tag) {
  return facet(() => search.run(tagQuery(t.name)))
}
function openBundle(name: string) {
  return facet(() => search.run(bundleQuery(name)))
}
/** A correction moved mail between bundles: the counts and the results show it as it is now. */
async function bundlesChanged() {
  void bundleState.load()
  if (searchActive.value) await search.run(search.query.value)
}

/** The conversation of a message that the Files place pointed at. */
async function showThreadOf(id: number) {
  search.group.value = 'messages'
  await searchFrom(`thread:${id}`)
}
function showThread() {
  const id = readerThread.value
  // A conversation is listed message by message: one row for it would hide the very messages being asked for.
  search.group.value = 'messages'
  if (id) void facet(() => search.run(`thread:${id}`))
}

/** Editing a chip: the box shows the query, with that clause selected. */
async function editChip(c: QueryChip) {
  search.text.value = search.query.value
  await nextTick()
  searchBox.value?.select(c.from, c.to)
}

function toggleIgnoredView() {
  return facet(() => search.run(toggleField(search.query.value, 'in', 'ignored')))
}

async function open(name: string) {
  view.value = 'mail'
  sidebarOverlay.value = false
  readerOpen.value = false
  await mail.openFolder(name)
  await refreshHidden()
  pushState()
}

async function choose(id: string | null, openReader = false) {
  if (openReader || smAndDown.value) readerOpen.value = id !== null
  await mail.select(id)
  pushState()
  // Opening a message reads it, in this app (READ-2). The server's \Seen is not touched.
  if (id) void setRead(id, true)
}

// ---- read state (G-03a): what the person has read in this app, never the server's \Seen ----
/** The ids of the messages read in this app, as far as the screen knows. Answers from the server always win. */
const readIds = shallowRef<Set<string>>(new Set())
/** Ids already asked about, so that a folder page is looked up once. */
const readAsked = new Set<string>()
/** Counts every write of read state; each write is stamped with the count it got. */
let writes = 0
const lastWrite = new Map<string, number>()

/**
 * Applies what the server said about these ids, except for any that were written after the question was asked: a
 * write made meanwhile is newer than an answer to an older question. Without this, a slow answer could undo a click.
 */
function applyRead(ids: string[], read: string[], asked: number) {
  const have = new Set(readIds.value)
  const yes = new Set(read)
  for (const id of ids) {
    if ((lastWrite.get(id) ?? 0) > asked) continue
    if (yes.has(id)) have.add(id)
    else have.delete(id)
  }
  readIds.value = have
}

/**
 * Asks the server which of these messages are read in the app, in one request per 200. Folder rows are asked once; search
 * results are asked every time they change, since their own answer may be older than a click made meanwhile.
 */
async function lookupRead(ids: string[], force = false) {
  const fresh = force ? ids : ids.filter((id) => !readAsked.has(id))
  if (!fresh.length) return
  fresh.forEach((id) => readAsked.add(id))
  for (let i = 0; i < fresh.length; i += 200) {
    const chunk = fresh.slice(i, i + 200)
    const asked = writes
    const res = await api.POST('/read-state/lookup', { body: { ids: chunk } })
    if (res.data) applyRead(chunk, res.data.read, asked)
    else chunk.forEach((id) => readAsked.delete(id)) // try again next time
  }
}

/** Marks a message read or unread in the app. The screen follows the server's answer. */
async function setRead(id: string, read: boolean) {
  const res = read
    ? await api.PUT('/messages/{id}/read', { params: { path: { id } } })
    : await api.DELETE('/messages/{id}/read', { params: { path: { id } } })
  if (res.error) return
  lastWrite.set(id, ++writes)
  applyRead([id], read ? [id] : [], writes)
}

function toggleReadSelected() {
  const id = mail.selectedId.value
  if (id) void setRead(id, !readIds.value.has(id))
}

const readerRead = computed(() => !!mail.selectedId.value && readIds.value.has(mail.selectedId.value))
function toggleReadOpen() {
  const id = mail.selectedId.value
  if (id) void setRead(id, !readIds.value.has(id))
}

watch(
  () => mail.rows.value,
  (rows) => void lookupRead(rows.map((r) => String(r.id))),
)
watch(search.hits, (hits) => void lookupRead(hits.map((h) => String(h.id)), true))

const selIndex = computed(() => listRows.value.findIndex((r) => r.id === mail.selectedId.value))

function move(delta: number) {
  const rows = listRows.value
  if (!rows.length) return
  const next = Math.min(rows.length - 1, Math.max(0, (selIndex.value < 0 ? (delta > 0 ? -1 : rows.length) : selIndex.value) + delta))
  void choose(rows[next]!.id)
}

/** Opens Help (the `?` button and key, the error under the search box, Connections). The address keeps the page: `?help=search`. */
function openHelp(page?: string, anchor = '') {
  void help.value?.show(page, anchor)
}
function helpPage(id: string) {
  void router.replace({ query: { ...route.query, help: id } })
}
let helpClosing: Promise<unknown> = Promise.resolve()
function helpClosed() {
  const rest = { ...route.query }
  delete rest.help
  helpClosing = router.replace({ query: rest })
}
/** "Try it" on an example in Help: the search is run in the mail view, once the address has lost `?help=`. */
async function helpTry(q: string) {
  await helpClosing
  await searchFrom(q)
}

function inField(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null
  return !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable || t.getAttribute('role') === 'separator')
}

function onKey(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    openPalette()
    return
  }
  if (e.key === '?' && !e.metaKey && !e.ctrlKey && !e.altKey && !inField(e) && !document.querySelector('dialog[open]')) {
    e.preventDefault()
    openHelp()
    return
  }
  // A window that is open owns the keyboard: j, k and Esc must not act on the list behind it, or take Esc from the window.
  if (e.metaKey || e.ctrlKey || e.altKey || inField(e) || view.value !== 'mail' || document.querySelector('dialog[open]')) return
  switch (e.key) {
    case 'j':
    case 'ArrowDown':
      move(1)
      break
    case 'k':
    case 'ArrowUp':
      move(-1)
      break
    case 'm':
      toggleReadSelected()
      break
    case 'l':
      tagOpen()
      break
    case 'c':
      caseOpen()
      break
    case 'Enter':
    case 'o':
      if (mail.selectedId.value) readerOpen.value = true
      break
    case 'Escape':
    case 'u':
      if (readerOpen.value) readerOpen.value = false
      else if (sidebarOverlay.value) sidebarOverlay.value = false
      break
    case '[':
      if (smAndDown.value) sidebarOverlay.value = !sidebarOverlay.value
      else sidebarOpen.value = !sidebarOpen.value
      break
    case '/':
      searchBox.value?.focus()
      break
    default:
      return
  }
  e.preventDefault()
}

onMounted(async () => {
  window.addEventListener('keydown', onKey)
  if (typeof route.query.help === 'string') openHelp(route.query.help)
  await mail.loadMailboxes()
  if (mail.connectNeeded.value) return
  const wanted = typeof route.query.f === 'string' ? route.query.f : ''
  const known = mail.mailboxes.value.some((m) => m.name === wanted && m.selectable)
  await mail.openFolder(known ? wanted : mail.defaultFolder())
  await refreshHidden()
  void ig.loadRules()
  void lensState.load()
  void tagState.load()
  void bundleState.load()
  void caseState.load()
  void exportState.load()
  void lensState.loadTemplates()
  // Counts change as mail arrives: they are read again now and then. (Live updates come with the watcher.)
  lensTimer = window.setInterval(() => {
    void lensState.load()
    void bundleState.load()
  }, 60_000)
  const m = typeof route.query.m === 'string' ? route.query.m : ''
  if (m && !mail.connectNeeded.value) {
    if (smAndDown.value) readerOpen.value = true
    await mail.select(m)
  }
  // A query in the address runs again on a fresh load. This waits for the folder to load, so the person may already have
  // searched by then: a search that is running or has run wins, and the address is not searched a second time.
  const q = typeof route.query.q === 'string' ? route.query.q : ''
  if (route.query.g === 'thread' || route.query.g === 'sender') search.group.value = route.query.g
  if (q && !search.query.value) {
    await search.run(q)
    void search.refreshIndexing()
  }
  pushState()
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKey)
  window.clearInterval(lensTimer)
})

// The server says the mailbox needs (re)connecting: go to the page that does it, and come back here afterwards.
watch(mail.connectNeeded, (why) => {
  if (why) void router.replace({ name: 'connect', query: { return: route.fullPath, ...(why === 'failed' ? { reason: 'failed' } : {}) } })
})

const groupChoices: { id: SearchGroup; label: string }[] = [
  { id: 'messages', label: 'Messages' },
  { id: 'thread', label: 'Conversations' },
  { id: 'sender', label: 'Senders' },
]
const folderTitle = computed(() => (searchActive.value ? 'Search results' : mail.folder.value || 'Mail'))
const status = computed(() => {
  if (searchActive.value) {
    if (search.loading.value && !search.hits.value.length) return 'Searching…'
    const n = search.total.value
    if (search.group.value !== 'messages') {
      const rows = search.hits.value.length
      const what = search.group.value === 'thread' ? (rows === 1 ? 'conversation' : 'conversations') : rows === 1 ? 'sender' : 'senders'
      return `${rows.toLocaleString('en')} ${what}, ${n.toLocaleString('en')} ${n === 1 ? 'message' : 'messages'}`
    }
    if (n > search.hits.value.length) return `${search.hits.value.length.toLocaleString('en')} shown of ${n.toLocaleString('en')}`
    return `${n.toLocaleString('en')} ${n === 1 ? 'result' : 'results'}`
  }
  if (mail.loadingList.value && !mail.rows.value.length) return 'Loading…'
  const shown = Math.max(0, mail.total.value - hiddenInFolder.value)
  return `${shown.toLocaleString('en')} ${shown === 1 ? 'message' : 'messages'}`
})
const isRead = (r: LiveRow) => readIds.value.has(String(r.id))
</script>

<template>
  <div class="frame">
    <header class="top">
      <button type="button" class="tool" :aria-label="smAndDown ? 'Open folders' : sidebarOpen ? 'Hide folders ([)' : 'Show folders ([)'" @click="smAndDown ? (sidebarOverlay = !sidebarOverlay) : (sidebarOpen = !sidebarOpen)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMenu" /></svg>
      </button>
      <span class="brand">Franking</span>
      <LiveSearchBox
        ref="searchBox"
        v-model="searchText"
        :error="searchError"
        :busy="search.loading.value"
        :suggest="suggestForBox"
        @submit="runSearch"
        @clear="clearSearch"
        @help="openHelp('search', SEARCH_ERRORS_ANCHOR)"
      />
      <button type="button" class="tool" aria-label="Help" aria-keyshortcuts="?" title="Help (?)" @click="openHelp()">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiHelpCircleOutline" /></svg>
      </button>
      <div class="tools">
        <button type="button" class="tool" :aria-label="`Theme: ${mode}. Press to change.`" :title="`Theme: ${mode}`" @click="cycle">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="themeIcon" /></svg>
        </button>
        <FrkUserMenu @connections="connections?.show()" />
      </div>
    </header>

    <div class="body">
      <aside v-if="showSidebar" class="sidebar" :style="{ width: `${sidebarWidth}px` }">
        <div class="sidecol">
          <LiveViewNav :view="view" @open="openPlace" />
          <LiveLensList
            :lenses="lensList"
            :templates="lensTemplates"
            :query="search.query.value"
            @open="openLens"
            @remove="removeLens"
            @add-template="addTemplate"
          />
          <LiveBundleList :bundles="bundleState.bundles.value" :pending="bundleState.pending.value" :query="search.query.value" @open="openBundle" />
          <LiveTagList :tags="tagState.tags.value" :query="search.query.value" @open="openTag" @manage="tagManager?.show()" />
          <LiveCaseList :cases="caseState.cases.value" :query="search.query.value" @open="openCase" @timeline="(c: Case) => caseTimeline?.show(c)" @manage="autoRules?.show()" />
          <LiveExportList :exports="exportState.exports.value" @remove="removeExport" />
          <div class="sidemain">
            <LiveFacetRail
              v-if="searchActive"
              :facets="search.facets.value"
              :query="search.query.value"
              :loading="search.loading.value"
              :rules="ig.rules.value"
              :ignored-view="ignoredView"
              @toggle-folder="(name: string) => facet(() => search.toggleFolder(name))"
              @toggle-attachments="facet(() => search.toggleAttachments())"
              @toggle-hidden="toggleIgnoredView"
              @delete-rule="deleteRule"
              @clear="clearSearch"
            />
            <LiveSidebar v-else :mailboxes="mail.sorted.value" :current="mail.folder.value" @open="open" />
          </div>
        </div>
      </aside>
      <FrkResizer v-if="showSidebar" v-model="sidebarWidth" orientation="vertical" :min="200" :max="360" label="Resize folders" />
      <template v-if="smAndDown && sidebarOverlay">
        <div class="scrim" @click="sidebarOverlay = false" />
        <aside class="sidebar overlay">
          <div class="sidecol">
            <LiveViewNav :view="view" @open="openPlace" />
            <LiveLensList
              :lenses="lensList"
              :templates="lensTemplates"
              :query="search.query.value"
              @open="openLens"
              @remove="removeLens"
              @add-template="addTemplate"
            />
            <LiveBundleList :bundles="bundleState.bundles.value" :pending="bundleState.pending.value" :query="search.query.value" @open="openBundle" />
            <LiveTagList :tags="tagState.tags.value" :query="search.query.value" @open="openTag" @manage="tagManager?.show()" />
            <LiveCaseList :cases="caseState.cases.value" :query="search.query.value" @open="openCase" @timeline="(c: Case) => caseTimeline?.show(c)" @manage="autoRules?.show()" />
            <LiveExportList :exports="exportState.exports.value" @remove="removeExport" />
            <div class="sidemain">
              <LiveFacetRail
                v-if="searchActive"
                :facets="search.facets.value"
                :query="search.query.value"
                :loading="search.loading.value"
                :rules="ig.rules.value"
                :ignored-view="ignoredView"
                @toggle-folder="(name: string) => facet(() => search.toggleFolder(name))"
                @toggle-attachments="facet(() => search.toggleAttachments())"
                @toggle-hidden="toggleIgnoredView"
                @delete-rule="deleteRule"
                @clear="clearSearch"
              />
              <LiveSidebar v-else :mailboxes="mail.sorted.value" :current="mail.folder.value" @open="open" />
            </div>
          </div>
        </aside>
      </template>

      <main v-if="view === 'mail'" ref="mainEl" class="main">
        <section class="listpane" aria-label="Messages" :style="smAndDown ? { flex: 1 } : { width: `${Math.min(listWidth, listMax)}px`, flex: 'none' }">
          <div class="listhead">
            <h1 class="title">{{ folderTitle }}</h1>
            <span class="count tnum" aria-live="polite">{{ status }}</span>
            <span class="spacer" />
            <button
              v-if="searchActive && !ignoredView && search.query.value"
              type="button"
              class="link-btn"
              @click="lensDialog?.show(search.query.value)"
            >
              Save as a lens
            </button>
            <button v-if="searchActive && !ignoredView && search.hits.value.length > 0" type="button" class="link-btn" @click="tagResults">Tag these…</button>
            <button v-if="searchActive && !ignoredView && search.hits.value.length > 0" type="button" class="link-btn" @click="caseResults">Add to a case…</button>
            <button v-if="searchActive && !ignoredView && search.hits.value.length > 0" type="button" class="link-btn" @click="exportResults">Export these…</button>
            <button
              v-if="searchActive && !ignoredView && search.hits.value.length > 0"
              type="button"
              class="link-btn"
              @click="ruleDialog?.show(search.query.value)"
            >
              Ignore these from now on…
            </button>
            <button v-if="!searchActive" type="button" class="tool small" aria-label="Reload this folder" title="Reload this folder" @click="open(mail.folder.value)">
              <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiRefresh" /></svg>
            </button>
            <div v-if="searchActive && !ignoredView" class="seg words" role="group" aria-label="Show results as">
              <button v-for="g in groupChoices" :key="g.id" type="button" :aria-pressed="search.group.value === g.id" @click="facet(() => search.setGroup(g.id))">{{ g.label }}</button>
            </div>
            <div class="seg" role="group" aria-label="Row density">
              <button type="button" :aria-pressed="density === 'comfortable'" title="Comfortable rows" @click="density = 'comfortable'">
                <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFormatListText" /></svg><span class="sr-only">Comfortable rows</span>
              </button>
              <button type="button" :aria-pressed="density === 'compact'" title="Compact rows" @click="density = 'compact'">
                <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFormatAlignJustify" /></svg><span class="sr-only">Compact rows</span>
              </button>
            </div>
          </div>

          <LiveQueryChips v-if="searchActive && !ignoredView" :chips="search.chips.value" @run="(q: string) => facet(() => search.run(q))" @edit="editChip" />
          <LiveScrubber
            v-if="searchActive"
            :buckets="search.buckets.value"
            :chosen="chosenMonth"
            @choose="(month: string) => facet(() => search.chooseTimelineMonth(month))"
          />
          <p v-if="searchActive && search.indexing.value" class="notice" role="status">
            The search index is still being built, so results may be missing mail.
          </p>
          <p v-if="ignoredView" class="notice calm" role="status">
            <template v-if="search.total.value">Hidden mail: {{ fmtCount(search.total.value) }}. Each message says why it is hidden. Show one again, or delete the rule that hides it.</template>
            <template v-else>Nothing is hidden.</template>
          </p>
          <p v-if="ruleNote" class="notice calm" role="status">{{ ruleNote }}</p>
          <p v-if="tagNote" class="notice calm" role="status">
            {{ tagNote.text }} <button v-if="tagNote.id" type="button" class="link-btn" @click="undoTag">Undo</button>
          </p>
          <p v-if="tagState.error.value && !tagNote" class="problem" role="alert">{{ tagState.error.value.detail || 'That did not work. Try again.' }}</p>
          <p v-if="lensState.error.value" class="problem" role="alert">{{ lensState.error.value.detail || 'That did not work. Try again.' }}</p>
          <p v-if="ig.error.value" class="problem" role="alert">{{ ig.error.value.detail || 'That did not work. Try again.' }}</p>

          <div class="listbody">
            <p v-if="!searchActive && mail.listError.value" class="problem" role="alert">
              {{ describe(mail.listError.value) }}
              <button type="button" class="link" @click="open(mail.folder.value)">Retry now</button>
            </p>
            <p v-else-if="!searchActive && mail.mailboxesError.value" class="problem" role="alert">
              {{ describe(mail.mailboxesError.value) }}
              <button type="button" class="link" @click="mail.loadMailboxes()">Retry now</button>
            </p>
            <div v-else-if="searchActive && !search.loading.value && !search.hits.value.length && !searchError" class="empty">
              <p class="lead">No message matches this search.</p>
              <p>Clear a filter in the rail, or try fewer words.</p>
            </div>
            <div v-else-if="!searchActive && !mail.loadingList.value && !mail.rows.value.length" class="empty">
              <p class="lead">This folder is empty.</p>
            </div>
            <FrkMessageList
              v-else
              :items="listRows"
              :selected-id="mail.selectedId.value"
              :density="density"
              :is-read="isRead"
              :reset-key="searchActive ? `search:${search.query.value}` : mail.folder.value"
              :now="now"
              @select="(r: LiveRow) => choose(r.id)"
              @open="(r: LiveRow) => choose(r.id, true)"
              @end="searchActive || mail.loadMore()"
            />
          </div>
        </section>

        <FrkResizer v-if="!smAndDown" v-model="listWidth" orientation="vertical" :min="420" :max="listMax" label="Resize message list" />

        <LiveRuleDialog ref="ruleDialog" :ignore="ig" @created="ruleMade" />
        <LiveLensDialog ref="lensDialog" :lenses="lensState" />
        <LiveTagManager ref="tagManager" :tags="tagState" @changed="tagsChanged" />
        <LiveCaseTimeline ref="caseTimeline" :cases="caseState" @search="(q: string) => facet(() => search.run(q))" @export="exportQuery" @changed="organizeChanged" />
        <LiveAutoRules ref="autoRules" :rules="ruleState" :tags="tagState.tags.value" :cases="caseState.cases.value" @changed="organizeChanged" />
        <LivePalette ref="palette" :tags="tagState.tags.value.map((t) => t.name)" :cases="caseState.cases.value.map((c) => c.name)" :screen-query="searchActive ? search.query.value : ''" @command="paletteCommand" @applied="organizeChanged" />

        <section v-if="!smAndDown" class="readerpane" aria-label="Reader">
          <LiveReader :message="mail.message.value" :loading="mail.loadingMessage.value" :error="mail.messageError.value" :image-error="mail.imageError.value" :show-back="false" :hidden="readerHidden" :hidden-by="readerHiddenBy" :ignore-error="ig.error.value" :read="readerRead" :thread-id="readerThread" :can-tag="!!readerContentId" :tags="readerTags" @tag="tagOpen" @show-thread="showThread" @toggle-read="toggleReadOpen" @ignore="ignoreOpen" @restore="showOpen" @load-images="mail.loadImages()" @trust-sender="(a) => mail.setSenderTrusted(a, true)" @forget-sender="(a) => mail.setSenderTrusted(a, false)">
            <template #bundle><LiveBundleInfo :message-id="mail.selectedId.value" :bundles="bundleState.bundles.value" @changed="bundlesChanged" /></template>
            <template #note><LiveNote :message-id="mail.selectedId.value" @changed="noteChanged" /></template>
          </LiveReader>
        </section>
        <section v-else-if="readerOpen && mail.selectedId.value" class="readerpane overlay" aria-label="Reader">
          <LiveReader :message="mail.message.value" :loading="mail.loadingMessage.value" :error="mail.messageError.value" :image-error="mail.imageError.value" :show-back="true" :hidden="readerHidden" :hidden-by="readerHiddenBy" :ignore-error="ig.error.value" :read="readerRead" :thread-id="readerThread" :can-tag="!!readerContentId" :tags="readerTags" @tag="tagOpen" @show-thread="showThread" @toggle-read="toggleReadOpen" @back="readerOpen = false" @ignore="ignoreOpen" @restore="showOpen" @load-images="mail.loadImages()" @trust-sender="(a) => mail.setSenderTrusted(a, true)" @forget-sender="(a) => mail.setSenderTrusted(a, false)">
            <template #bundle><LiveBundleInfo :message-id="mail.selectedId.value" :bundles="bundleState.bundles.value" @changed="bundlesChanged" /></template>
            <template #note><LiveNote :message-id="mail.selectedId.value" @changed="noteChanged" /></template>
          </LiveReader>
        </section>
      </main>
      <main v-else class="main">
        <LiveCorrespondents v-if="view === 'people'" @search="searchFrom" />
        <LiveFiles
          v-else-if="view === 'files'"
          ref="filesPlace"
          :suggest="suggestForBox"
          :note="tagNote"
          @jump="jumpTo"
          @thread="showThreadOf"
          @label="(t) => tagDialog?.show(t)"
          @export="(t) => exportDialog?.show({ ...t, format: 'attachments-zip' })"
          @case="(t) => caseDialog?.show(t)"
          @undo="undoTag"
          @help="(page: string, anchor?: string) => openHelp(page, anchor)"
        />
        <LiveShelf v-else @jump="jumpTo" />
      </main>
    </div>
    <!-- The dialogs that put something on a selection are shared by the mail and the Files place. -->
    <LiveTagDialog ref="tagDialog" :tags="tagState" @applied="tagged" />
    <LiveExportDialog ref="exportDialog" :exports="exportState" @started="exportStarted" />
    <LiveCaseDialog ref="caseDialog" :cases="caseState" @applied="tagged" />
    <LiveConnections ref="connections" :lenses="lensList" :folders="mail.sorted.value" :cases="caseState.cases.value" :bundles="bundleState.bundles.value" @help="(page: string) => openHelp(page)" />
    <LiveHelp ref="help" @page="helpPage" @close="helpClosed" @try="helpTry" />
  </div>
</template>

<style scoped>
.frame {
  display: flex;
  flex-direction: column;
  height: 100dvh;
  background: var(--frk-paper);
  color: var(--frk-ink);
}
.top {
  flex: none;
  display: flex;
  align-items: center;
  gap: 10px;
  height: 52px;
  padding: 0 12px;
  border-bottom: 1px solid var(--frk-hairline);
}
.brand {
  font-weight: 700;
  font-size: 16px;
}
.sidecol {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
}
.sidemain {
  flex: 1;
  min-height: 0;
}
.link-btn {
  all: unset;
  cursor: pointer;
  font-size: 13px;
  color: var(--frk-registered);
  text-decoration: underline;
}
.link-btn:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.notice.calm {
  color: var(--frk-ink-muted);
}
.notice {
  flex: none;
  margin: 0;
  padding: 6px 12px;
  font-size: 13px;
  color: var(--frk-pending);
  background: var(--frk-frame);
  border-bottom: 1px solid var(--frk-hairline);
}
.tools {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 2px;
}
.tool {
  all: unset;
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  color: var(--frk-ink);
}
.tool.small {
  width: 28px;
  height: 28px;
}
.tool:hover {
  background: var(--frk-hover);
}
.tool:focus-visible,
.seg button:focus-visible,
.link:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
svg {
  width: 20px;
  height: 20px;
  fill: currentColor;
}
.body {
  flex: 1;
  min-height: 0;
  display: flex;
  position: relative;
}
.sidebar {
  flex: none;
  min-height: 0;
}
.sidebar.overlay {
  position: absolute;
  inset: 0 auto 0 0;
  z-index: 30;
  width: 280px;
  border-right: 1px solid var(--frk-hairline);
}
.scrim {
  position: absolute;
  inset: 0;
  z-index: 29;
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
.main {
  flex: 1;
  min-width: 0;
  display: flex;
  position: relative;
}
.listpane {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}
.listhead {
  flex: none;
  display: flex;
  flex-wrap: wrap; /* more than fits on one row: the actions wrap rather than push the pane wider */
  align-items: center;
  gap: 4px 12px;
  min-height: 36px;
  padding: 2px 12px;
  background: var(--frk-frame);
  border-bottom: 1px solid var(--frk-hairline);
}
.title {
  margin: 0;
  font-size: 14px;
  font-weight: 700;
}
.count {
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.spacer {
  flex: 1;
}
.seg {
  flex: none;
  display: flex;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  overflow: hidden;
}
.seg button {
  all: unset;
  display: grid;
  place-items: center;
  width: 30px;
  height: 24px;
  cursor: pointer;
  color: var(--frk-ink-muted);
}
.seg button:hover {
  background: var(--frk-hover);
}
.seg button[aria-pressed='true'] {
  background: var(--frk-select);
  color: var(--frk-registered);
}
.seg.words button {
  width: auto;
  padding: 0 10px;
  font-size: 12px;
}
.seg svg {
  width: 18px;
  height: 18px;
}
.listbody {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}
.listbody > :first-child {
  flex: 1;
  min-height: 0;
}
.readerpane {
  flex: 1;
  min-width: 0;
  min-height: 0;
}
.readerpane.overlay {
  position: absolute;
  inset: 0;
  z-index: 10;
  background: var(--frk-paper);
}
.problem {
  margin: 16px 12px;
  padding: 10px 12px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
  flex: none !important;
}
.link {
  all: unset;
  cursor: pointer;
  margin-left: 8px;
  color: var(--frk-registered);
  text-decoration: underline;
}
.empty {
  display: grid;
  place-content: center;
  text-align: center;
  color: var(--frk-ink-muted);
}
.lead {
  font-size: 16px;
  font-weight: 600;
  margin: 0;
}
@media (max-width: 839px) {
  .brand {
    display: none;
  }
}
</style>
