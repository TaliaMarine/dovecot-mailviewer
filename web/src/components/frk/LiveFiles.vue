<script setup lang="ts">
// The Files place (docs/spec/15): the attachments of the mail as a virtual file system. Three panes: the directories of a root (labels,
// people, folders, dates or types), the files of the open directory, and the open file with the message it came from. A search box at
// the top is the scope: it narrows the counts of the tree and the files, and `attachment:word` looks inside files and lists only the
// files that hold the word. Labelling and exporting a directory or a choice of files are the same staged bulk actions as everywhere:
// this place only says what they act on, and the dialogs of the mail view do the rest.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useStorage } from '@vueuse/core'
import { mdiHelpCircleOutline } from '@mdi/js'
import { describe } from '@/api/problems'
import { useFiles } from '@/composables/useFiles'
import type { QueryChip } from '@/composables/useSearch'
import type { Selection } from '@/composables/useTags'
import type { Completion } from '@/search/suggest'
import type { TypedTerm } from '@/search/terms'
import { dirLabel, filesText, readState, ROOT_IDS, ROOTS, sameState, SORTS, STATE_KEYS, writeState, type FileEntry, type FileLocation, type FileRoot, type FileSort } from '@/files/state'
import LiveFilesList from './LiveFilesList.vue'
import LiveFilesPreview from './LiveFilesPreview.vue'
import LiveFilesTree from './LiveFilesTree.vue'
import LiveQueryChips from './LiveQueryChips.vue'
import LiveSearchBox from './LiveSearchBox.vue'

/** What a bulk action is asked to act on, and how to call it in the dialog. */
type Target = { label: string; selection: Selection }
defineProps<{
  suggest?: (term: TypedTerm) => Promise<Completion[]>
  /** What the last bulk action said, with its Undo (the same notice the mail view shows). */
  note?: { text: string; id: number | null } | null
}>()
const emit = defineEmits<{
  jump: [messageId: string]
  thread: [threadId: number]
  label: [target: Target]
  export: [target: Target]
  case: [target: Target]
  undo: []
  help: [page: string, anchor?: string]
}>()

const route = useRoute()
const router = useRouter()
const f = useFiles()
const box = ref<InstanceType<typeof LiveSearchBox>>()
const viewMode = useStorage<'list' | 'grid'>('frk.files.view', 'list')
/** Which pane shows on a phone, where there is room for one. */
const pane = ref<'tree' | 'files' | 'preview'>('files')

// ---- the address ----
const fromAddress = () => readState(route.query)
/** The address follows the state: a new directory or root is a step of history (Back returns to it), the rest is a change in place. */
watch(
  () => f.state.value,
  (s) => {
    const at = fromAddress()
    if (sameState(at, s)) return
    const step = at.root !== s.root || at.path.length !== s.path.length || at.path.some((p, i) => p !== s.path[i])
    const query = { ...route.query }
    for (const k of STATE_KEYS) delete query[k]
    const go = step ? router.push : router.replace
    void go.call(router, { query: { ...query, ...writeState(s) } })
  },
)
/** Back, Forward or a link: the state follows the address. */
watch(
  () => STATE_KEYS.map((k) => JSON.stringify(route.query[k] ?? null)).join('|'),
  () => {
    if (route.query.v !== 'files') return
    const at = fromAddress()
    if (!sameState(at, f.state.value)) void f.go(at)
  },
)

// ---- the scope ----
const draft = ref(fromAddress().fq)
let scopeTimer = 0
const scope = computed(() => f.state.value.fq.trim())
const scopeError = computed(() => {
  const e = f.error.value
  if (!e) return null
  return e.status === 400 ? e.detail || 'That search could not be read.' : null
})
watch(draft, (text) => {
  window.clearTimeout(scopeTimer)
  scopeTimer = window.setTimeout(() => void setScope(text), 650)
})
watch(scope, (s) => {
  if (s !== draft.value.trim()) draft.value = s
})
async function setScope(text: string) {
  window.clearTimeout(scopeTimer)
  await f.go({ fq: text.trim() })
}
const submitScope = () => setScope(draft.value)
function clearScope() {
  draft.value = ''
  void setScope('')
}
async function tryScope(q: string) {
  draft.value = q
  await setScope(q)
  if (q.endsWith(':')) box.value?.focus() // a term that wants a word after it
}
async function editChip(c: QueryChip) {
  draft.value = scope.value
  await nextTick()
  box.value?.select(c.from, c.to)
}
const runChip = (q: string) => {
  draft.value = q
  void setScope(q)
}
const EXAMPLES: { what: string; q: string }[] = [
  { what: 'Only PDFs', q: 'ext:pdf' },
  { what: 'Words inside files', q: 'attachment:invoice' },
  { what: 'From last year', q: 'newer:1y' },
]

// ---- moving about ----
const atRoot = computed(() => f.state.value.path.length === 0)
const crumbs = computed(() => {
  const s = f.state.value
  const out = [{ text: ROOTS.find((r) => r.id === s.root)!.label, path: [] as string[], last: s.path.length === 0 }]
  s.path.forEach((name, i) => {
    const at = s.path.slice(0, i + 1)
    out.push({ text: dirLabel(s.root, { name, title: f.titleOf(at) ?? '', path: at, pseudo: false }), path: at, last: i === s.path.length - 1 })
  })
  return out
})
function openDir(path: string[]) {
  void f.go({ path })
  pane.value = 'files'
}
function switchRoot(root: FileRoot) {
  void f.go({ root })
}
function stepRoot(delta: number) {
  const i = ROOT_IDS.indexOf(f.state.value.root)
  switchRoot(ROOT_IDS[(i + delta + ROOT_IDS.length) % ROOT_IDS.length]!)
}
function showPlace(loc: FileLocation) {
  const file = f.state.value.file
  void f.go({ root: loc.root as FileRoot, path: [...loc.path], file })
  pane.value = 'files'
}
const setRecursive = (e: Event) => void f.go({ recursive: (e.target as HTMLInputElement).checked })
const setSort = (e: Event) => void f.setSort((e.target as HTMLSelectElement).value as FileSort)

// ---- actions ----
const bulk = f.bulk
function labelThese() {
  const b = bulk.value
  if (b.ok) emit('label', { label: b.label, selection: b.selection })
}
function exportThese() {
  const b = bulk.value
  if (b.ok) emit('export', { label: b.label, selection: b.selection })
}
function caseThese() {
  const b = bulk.value
  if (b.ok) emit('case', { label: b.label, selection: b.selection })
}
/** One file's own actions: its newest message, by id. */
const one = (file: FileEntry) => ({ selection: { ids: [file.latest.id] }, label: `the message that carried ${file.filename || 'this file'}` })
const labelFile = (file: FileEntry) => emit('label', one(file))
const caseFile = (file: FileEntry) => emit('case', one(file))
const showMessage = (file: FileEntry) => file.latest.message_id && emit('jump', file.latest.message_id)
/** The keyboard's `l`: the files that are chosen, or else the file that has the focus. */
function labelFromKeys() {
  if (f.chosenItems.value.length) return labelThese()
  const file = f.items.value.find((i) => i.sha256 === f.focusSha.value) ?? f.open.value
  if (file) labelFile(file)
}

defineExpose({ refresh: () => f.refresh() })

// ---- the keyboard of the place ----
function inField(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null
  return !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.tagName === 'SELECT' || t.isContentEditable)
}
function onKey(e: KeyboardEvent) {
  if (e.metaKey || e.ctrlKey || e.altKey || inField(e) || document.querySelector('dialog[open]')) return
  switch (e.key) {
    case '/':
      box.value?.focus()
      break
    case '[':
      stepRoot(-1)
      break
    case ']':
      stepRoot(1)
      break
    case 'Escape':
      // One layer at a time: the files that are chosen, then the scope.
      if (f.chosenItems.value.length) f.clearChosen()
      else if (scope.value) clearScope()
      else return
      break
    default:
      return
  }
  e.preventDefault()
}

onMounted(async () => {
  window.addEventListener('keydown', onKey)
  await f.init(fromAddress())
  // A link to one file opens its preview, which on a phone is its own pane.
  if (f.state.value.file) pane.value = 'preview'
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKey)
  window.clearTimeout(scopeTimer)
})

const total = computed(() => filesText(f.total.value))
const helpToScope = () => emit('help', 'search', 'what-is-refused-and-what-to-use-instead')
</script>

<template>
  <section class="files" aria-label="Files">
    <header class="head">
      <h1>Files</h1>
      <span class="spacer" />
      <label class="sortfield">
        <span>Order</span>
        <select :value="f.sort.value" @change="setSort">
          <option v-for="s in SORTS" :key="s.id" :value="s.id">{{ s.label }}</option>
        </select>
      </label>
      <div class="seg words" role="group" aria-label="Show files as">
        <button type="button" :aria-pressed="viewMode === 'list'" @click="viewMode = 'list'">List</button>
        <button type="button" :aria-pressed="viewMode === 'grid'" @click="viewMode = 'grid'">Grid</button>
      </div>
      <button type="button" class="helplink" @click="emit('help', 'files')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiHelpCircleOutline" /></svg>
        Files help
      </button>
    </header>

    <div class="scopebar">
      <LiveSearchBox
        ref="box"
        v-model="draft"
        label="Scope the files by a search"
        placeholder="Narrow the files: ext:pdf  attachment:invoice  from:alice  newer:1y"
        :error="scopeError"
        :busy="f.loading.value"
        :suggest="suggest"
        @submit="submitScope"
        @clear="clearScope"
        @help="helpToScope"
      />
      <LiveQueryChips v-if="scope && !scopeError" :chips="f.chips.value" @run="runChip" @edit="editChip" />
      <p class="hints">
        <span class="lead">Try</span>
        <button v-for="x in EXAMPLES" :key="x.q" type="button" class="example" :aria-label="`${x.what}: ${x.q}`" @click="tryScope(x.q)">
          {{ x.what }}: <code>{{ x.q }}</code>
        </button>
        <button type="button" class="link" @click="emit('help', 'search')">Search help</button>
      </p>
    </div>

    <p v-if="note" class="notice" role="status">
      {{ note.text }} <button v-if="note.id" type="button" class="link" @click="emit('undo')">Undo</button>
    </p>
    <p v-if="f.notice.value" class="notice" role="status">{{ f.notice.value }}</p>

    <nav class="panenav" aria-label="Panes">
      <button type="button" :aria-pressed="pane === 'tree'" @click="pane = 'tree'">Directories</button>
      <button type="button" :aria-pressed="pane === 'files'" @click="pane = 'files'">Files</button>
      <button type="button" :aria-pressed="pane === 'preview'" :disabled="!f.state.value.file" @click="pane = 'preview'">Preview</button>
    </nav>

    <div class="panes" :data-pane="pane">
      <div class="pane tree"><LiveFilesTree :f="f" @open="openDir" @root="switchRoot" @help="(p: string) => emit('help', p)" /></div>

      <div class="pane middle">
        <div class="midhead">
          <nav class="crumbs" aria-label="Where you are">
            <ol>
              <li v-for="c in crumbs" :key="c.path.join('/')">
                <span v-if="c.last" class="here" aria-current="page">{{ c.text }}</span>
                <button v-else type="button" class="crumb" @click="openDir(c.path)">{{ c.text }}</button>
              </li>
            </ol>
          </nav>
          <p class="count tnum">
            <template v-if="f.loading.value && !f.items.value.length">Loading…</template>
            <template v-else>{{ total }}</template>
          </p>
          <label class="rec" :title="atRoot ? 'The top of a root holds no file itself: all of its files are listed.' : undefined">
            <input type="checkbox" :checked="f.state.value.recursive || atRoot" :disabled="atRoot" @change="setRecursive" />
            Include subfolders
          </label>
          <p v-if="scope" class="pill">
            Scope: <code>{{ scope }}</code>
            <button type="button" class="x" aria-label="Clear the scope" title="Clear the scope" @click="clearScope">×</button>
          </p>
        </div>

        <p v-if="f.pending.value" class="pending" role="status">{{ f.pending.value.toLocaleString('en') }} {{ f.pending.value === 1 ? 'message is' : 'messages are' }} still being read: the list is not complete yet.</p>

        <div class="bulk" role="toolbar" aria-label="Actions on these files">
          <span class="what">{{ bulk.ok ? `Acts on ${bulk.what}` : '' }}</span>
          <button type="button" class="act" :disabled="!bulk.ok" @click="labelThese">Label these…</button>
          <button type="button" class="act" :disabled="!bulk.ok" @click="exportThese">Export these…</button>
          <button type="button" class="act" :disabled="!bulk.ok" @click="caseThese">Add to a case…</button>
        </div>
        <p v-if="!bulk.ok" class="note">{{ bulk.reason }}</p>
        <p v-else-if="bulk.approximate" class="note">Approximate: this selects every message with a file of this kind.</p>
        <p v-if="f.error.value && !scopeError" class="note bad" role="alert">{{ describe(f.error.value) }}</p>

        <div class="scroller">
          <LiveFilesList
            :f="f"
            :view="viewMode"
            :scoped="!!scope"
            @open="openDir"
            @opened="pane = 'preview'"
            @message="showMessage"
            @label="labelFromKeys"
            @scope="tryScope"
            @recursive="f.go({ recursive: true })"
          />
        </div>
      </div>

      <div class="pane right">
        <LiveFilesPreview :f="f" @message="(id: string) => emit('jump', id)" @thread="(id: number) => emit('thread', id)" @label="labelFile" @case="caseFile" @place="showPlace" @scope="clearScope" />
      </div>
    </div>

    <p class="sr-only" role="status" aria-live="polite">{{ f.announcement.value }}</p>
  </section>
</template>

<style scoped>
.files {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background: var(--frk-paper);
  color: var(--frk-ink);
}
.head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  padding: 10px 16px 0;
}
h1 {
  margin: 0;
  font-size: 16px;
}
.spacer {
  flex: 1;
}
.sortfield {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.sortfield select {
  height: 26px;
  font: inherit;
  color: var(--frk-ink);
  background: var(--frk-paper);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
}
.seg {
  display: flex;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  overflow: hidden;
}
.seg button {
  all: unset;
  padding: 2px 10px;
  height: 24px;
  box-sizing: border-box;
  font-size: 12px;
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
.helplink,
.link,
.example,
.crumb {
  all: unset;
  cursor: pointer;
  color: var(--frk-registered);
}
.helplink {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 13px;
  text-decoration: underline;
}
.helplink svg {
  width: 16px;
  height: 16px;
  fill: currentColor;
}
.link {
  text-decoration: underline;
}
.helplink:focus-visible,
.link:focus-visible,
.example:focus-visible,
.crumb:focus-visible,
.act:focus-visible,
.seg button:focus-visible,
.sortfield select:focus-visible,
.x:focus-visible,
.panenav button:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.scopebar {
  padding: 8px 16px 6px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.scopebar :deep(.search) {
  max-width: none;
}
.scopebar :deep(.chips) {
  padding: 2px 0 0;
}
.hints {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 10px;
  margin: 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.hints .lead {
  font-weight: 600;
}
.example {
  padding: 0 8px;
  min-height: 24px;
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--frk-hairline);
  border-radius: 12px;
  color: var(--frk-ink);
  background: var(--frk-paper);
}
.example:hover {
  background: var(--frk-hover);
}
.example code,
.pill code {
  font-family: var(--frk-mono);
  font-size: 12px;
}
.notice {
  margin: 0;
  padding: 6px 16px;
  font-size: 13px;
  background: var(--frk-frame);
  border-top: 1px solid var(--frk-hairline);
  color: var(--frk-ink-muted);
}
.panenav {
  display: none;
}
.panes {
  flex: 1;
  min-height: 0;
  display: grid;
  grid-template-columns: 260px minmax(0, 1.3fr) minmax(320px, 1fr);
  border-top: 1px solid var(--frk-hairline);
}
.pane {
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}
.pane.middle {
  display: flex;
  flex-direction: column;
  border-left: 1px solid var(--frk-hairline);
  border-right: 1px solid var(--frk-hairline);
}
.scroller {
  flex: 1;
  min-height: 0;
  overflow: auto;
}
.midhead {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 14px;
  padding: 8px 12px 0;
}
.crumbs ol {
  display: flex;
  flex-wrap: wrap;
  list-style: none;
  margin: 0;
  padding: 0;
  font-size: 14px;
}
.crumbs li + li::before {
  content: '›';
  margin: 0 6px;
  color: var(--frk-ink-muted);
}
.crumb {
  text-decoration: underline;
}
.here {
  font-weight: 600;
}
.count {
  margin: 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.rec {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
}
.pill {
  margin: 0;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 0 4px 0 10px;
  min-height: 24px;
  border: 1px solid var(--frk-registered);
  border-radius: 12px;
  font-size: 13px;
  background: var(--frk-select);
  max-width: 100%;
}
.pill code {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.x {
  all: unset;
  cursor: pointer;
  width: 20px;
  height: 20px;
  display: grid;
  place-items: center;
  border-radius: 10px;
  font-size: 16px;
  line-height: 1;
}
.x:hover {
  background: var(--frk-hover);
}
.pending {
  margin: 6px 12px 0;
  font-size: 13px;
  color: var(--frk-pending);
}
.bulk {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  padding: 8px 12px 0;
}
.what {
  flex: 1 1 auto;
  min-width: 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.act {
  all: unset;
  box-sizing: border-box;
  min-height: 28px;
  padding: 0 10px;
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  cursor: pointer;
  font-size: 13px;
}
.act:hover:not(:disabled) {
  background: var(--frk-hover);
}
.act:disabled {
  color: var(--frk-ink-muted);
  cursor: default;
}
.note {
  margin: 4px 12px 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.note.bad {
  color: var(--frk-franked);
}
@media (max-width: 1100px) {
  .panes {
    grid-template-columns: 220px minmax(0, 1fr) minmax(300px, 0.9fr);
  }
}
@media (max-width: 900px) {
  .panenav {
    display: flex;
    gap: 4px;
    padding: 6px 16px;
    border-top: 1px solid var(--frk-hairline);
  }
  .panenav button {
    all: unset;
    flex: 1;
    min-height: 44px;
    display: grid;
    place-items: center;
    border: 1px solid var(--frk-hairline);
    border-radius: var(--frk-radius-control);
    cursor: pointer;
  }
  .panenav button[aria-pressed='true'] {
    background: var(--frk-select);
    border-color: var(--frk-registered);
    font-weight: 600;
  }
  .panenav button:disabled {
    color: var(--frk-ink-muted);
    cursor: default;
  }
  .panes {
    display: block;
    border-top: 0;
  }
  .pane {
    height: 100%;
    overflow: auto;
  }
  .panes[data-pane='tree'] .pane:not(.tree),
  .panes[data-pane='files'] .pane:not(.middle),
  .panes[data-pane='preview'] .pane:not(.right) {
    display: none;
  }
  .pane.middle {
    border: 0;
  }
}
</style>
