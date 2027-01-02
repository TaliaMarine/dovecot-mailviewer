<script setup lang="ts">
// The middle pane of the Files place (docs/spec/15 §11.2): the directories in the open directory, and its files, each file once however
// often it was sent, as a list or as cards. The files are a multi-select listbox with a roving focus: arrows move, Shift extends, Space
// chooses, Enter opens the preview, `o` the message, `l` the label.
import { computed, nextTick, ref } from 'vue'
import { mdiFolderOutline } from '@mdi/js'
import { describe } from '@/api/problems'
import type { Files } from '@/composables/useFiles'
import { sizeText } from '@/composables/useShelf'
import { KIND_ICONS } from '@/files/icons'
import { columnsOf, moveFocus } from '@/files/selection'
import { dirLabel, filesText, type FileEntry } from '@/files/state'

const props = defineProps<{ f: Files; view: 'list' | 'grid'; scoped: boolean }>()
const emit = defineEmits<{ open: [path: string[]]; opened: []; message: [file: FileEntry]; label: []; scope: [query: string]; choseFile: []; recursive: [] }>()

const listEl = ref<HTMLElement>()
const items = computed(() => props.f.items.value)
const chosen = computed(() => props.f.picked.value.selected)
const active = computed(() => {
  const s = props.f.focusSha.value
  return items.value.some((i) => i.sha256 === s) ? s : (items.value[0]?.sha256 ?? '')
})
const root = computed(() => props.f.state.value.root)

const KIND_WORD: Record<FileEntry['kind'], string> = { image: 'Image', pdf: 'PDF', document: 'Document', spreadsheet: 'Spreadsheet', presentation: 'Presentation', archive: 'Archive', media: 'Audio or video', other: 'File' }
const day = (iso: string) => new Date(iso).toLocaleDateString('en', { year: 'numeric', month: 'short', day: 'numeric' })
const sender = (it: FileEntry) => it.latest.from.name || it.latest.from.address || 'unknown sender'
const sentWord = (n: number) => (n === 1 ? 'once' : `${n} times`)
const fmt = (n: number) => n.toLocaleString('en')

async function focusSha(sha: string) {
  props.f.setFocus(sha)
  await nextTick()
  listEl.value?.querySelector<HTMLElement>(`[data-sha="${sha}"]`)?.focus()
}

function columns(): number {
  if (props.view !== 'grid' || !listEl.value) return 1
  return columnsOf([...listEl.value.querySelectorAll<HTMLElement>('[role="option"]')].map((o) => o.offsetTop))
}

function openFile(it: FileEntry) {
  props.f.openFile(it)
  emit('opened')
}

function click(e: MouseEvent, it: FileEntry) {
  const mods = { shift: e.shiftKey, ctrl: e.ctrlKey || e.metaKey }
  props.f.choose(it.sha256, mods)
  if (!mods.shift && !mods.ctrl) openFile(it)
  emit('choseFile')
}

function onKey(e: KeyboardEvent) {
  if (e.altKey || e.ctrlKey || e.metaKey) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a' && items.value.length) {
      e.preventDefault()
      props.f.chooseAll()
    }
    return
  }
  const list = items.value
  const at = Math.max(0, list.findIndex((i) => i.sha256 === active.value))
  const here = list[at]
  if (!here) return
  if (e.key === ' ') {
    e.preventDefault()
    props.f.toggleChosen(here.sha256)
    return
  }
  if (e.key === 'Enter') {
    e.preventDefault()
    openFile(here)
    return
  }
  if (e.key === 'o') {
    e.preventDefault()
    emit('message', here)
    return
  }
  if (e.key === 'l') {
    e.preventDefault()
    emit('label')
    return
  }
  const to = moveFocus(at, list.length, columns(), e.key)
  if (to === null) return
  e.preventDefault()
  const target = list[to]!
  if (e.shiftKey) {
    if (props.f.picked.value.anchor === null) props.f.choose(here.sha256)
    props.f.choose(target.sha256, { shift: true })
  }
  void focusSha(target.sha256)
}
</script>

<template>
  <div class="listpane">
    <nav v-if="f.children.value.length" class="dirs" :aria-label="`Directories in ${f.where.value}`">
      <ul>
        <li v-for="d in f.children.value" :key="d.path.join('/')">
          <button type="button" class="dir" :class="{ dim: d.files === 0 }" @click="emit('open', d.path)">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFolderOutline" /></svg>
            <span class="dname">{{ dirLabel(root, d) }}</span>
            <span class="n tnum">{{ fmt(d.files) }}<span class="sr-only">{{ d.files === 1 ? ' file' : ' files' }}</span></span>
          </button>
        </li>
      </ul>
    </nav>

    <p v-if="f.error.value && f.error.value.status !== 400" class="problem" role="alert">
      {{ describe(f.error.value) }} <button type="button" class="link" @click="f.loadFiles()">Try again</button>
    </p>

    <p v-if="f.loading.value && !items.length && !f.error.value" class="msg" role="status">Loading the files…</p>
    <div v-else-if="f.loadedOnce.value && !items.length && !f.error.value" class="msg empty">
      <p class="lead">{{ scoped ? 'No file matches this scope here.' : f.state.value.path.length ? 'No file sits directly in this directory.' : 'There is no file to list.' }}</p>
      <p v-if="scoped">
        Take the scope off, or look inside the files with <button type="button" class="link" @click="emit('scope', 'attachment:')">attachment:word</button>
        (for example <button type="button" class="link" @click="emit('scope', 'attachment:invoice')">attachment:invoice</button>).
      </p>
      <p v-else-if="f.state.value.path.length && !f.state.value.recursive">
        <template v-if="f.currentDir.value?.files">
          The {{ filesText(f.currentDir.value.files) }} of this directory are in its subfolders.
          <button type="button" class="link" @click="emit('recursive')">Include subfolders</button>
        </template>
        <template v-else>Nothing is in this directory.</template>
      </p>
    </div>

    <div v-if="items.length && view === 'list'" class="colhead" aria-hidden="true">
      <span class="c-name">Name</span><span class="c-labels">Labels</span><span class="c-size">Size</span><span class="c-from">Newest sender</span><span class="c-date">Date</span><span class="c-sent">Sent</span>
    </div>
    <ul
      v-if="items.length"
      ref="listEl"
      class="files"
      :class="view"
      role="listbox"
      aria-multiselectable="true"
      :aria-label="`Files in ${f.where.value}`"
      :aria-busy="f.loading.value"
      @keydown="onKey"
    >
      <li
        v-for="it in items"
        :key="it.sha256"
        role="option"
        class="file"
        :class="{ on: chosen.has(it.sha256), open: f.state.value.file === it.sha256 }"
        :data-sha="it.sha256"
        :aria-selected="chosen.has(it.sha256)"
        :tabindex="it.sha256 === active ? 0 : -1"
        @click="click($event, it)"
        @focus="f.setFocus(it.sha256)"
      >
        <svg class="kind" viewBox="0 0 24 24" aria-hidden="true"><path :d="KIND_ICONS[it.kind]" /></svg>
        <span class="c-name">
          <span class="fname" dir="auto">{{ it.filename || '(no name)' }}</span>
          <span v-if="view === 'grid'" class="sub">{{ sizeText(it.size_bytes) }} · {{ it.ext ? `.${it.ext}` : KIND_WORD[it.kind] }}</span>
        </span>
        <span class="sr-only">{{ KIND_WORD[it.kind] }}</span>
        <span class="c-labels">
          <span class="sr-only">{{ it.labels.length ? 'labelled ' : 'no label' }}</span>
          <span v-for="l in it.labels.slice(0, 3)" :key="l" class="chip">{{ l }}</span>
          <span v-if="it.labels.length > 3" class="chip more">+{{ it.labels.length - 3 }}<span class="sr-only">{{ ' more' }}</span></span>
        </span>
        <span v-if="view === 'list'" class="c-size tnum">{{ sizeText(it.size_bytes) }}</span>
        <span v-if="view === 'list'" class="c-from"><span class="sr-only">{{ 'from ' }}</span>{{ sender(it) }}</span>
        <span v-if="view === 'list'" class="c-date tnum">{{ day(it.last_at) }}</span>
        <span class="c-sent tnum"><span aria-hidden="true">{{ it.copies > 1 ? `×${it.copies}` : '' }}</span><span class="sr-only">{{ `sent ${sentWord(it.copies)}` }}</span></span>
      </li>
    </ul>
    <div v-if="f.next.value" class="more">
      <button type="button" class="morebtn" :disabled="f.loading.value" @click="f.more()">Show more files ({{ fmt(items.length) }} of {{ fmt(f.total.value) }})</button>
    </div>
    <p v-if="items.length" class="foot tnum">{{ filesText(f.total.value) }}<template v-if="f.chosenItems.value.length">, {{ fmt(f.chosenItems.value.length) }} chosen</template></p>
  </div>
</template>

<style scoped>
.listpane {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.dirs ul {
  list-style: none;
  margin: 0;
  padding: 8px 12px 0;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.dir {
  all: unset;
  box-sizing: border-box;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-height: 30px;
  max-width: 100%;
  padding: 0 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-frame);
  cursor: pointer;
}
.dir:hover {
  background: var(--frk-hover);
}
.dir svg {
  width: 18px;
  height: 18px;
  fill: currentColor;
  color: var(--frk-ink-muted);
  flex: none;
}
.dir.dim .dname {
  color: var(--frk-ink-muted);
  font-style: italic;
}
.dname {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.n {
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.dir:focus-visible,
.link:focus-visible,
.morebtn:focus-visible,
.file:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.msg,
.problem {
  margin: 12px;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.problem {
  color: var(--frk-franked);
}
.msg p {
  margin: 0 0 6px;
}
.lead {
  color: var(--frk-ink);
  font-weight: 600;
}
.link {
  all: unset;
  cursor: pointer;
  color: var(--frk-registered);
  text-decoration: underline;
}
.colhead,
.files.list .file {
  display: grid;
  grid-template-columns: minmax(160px, 2.2fr) minmax(90px, 1.4fr) 64px minmax(90px, 1fr) 96px 44px;
  align-items: center;
  gap: 10px;
}
.colhead {
  padding: 6px 12px 4px 40px;
  font-size: 11px;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: var(--frk-ink-muted);
  border-bottom: 1px solid var(--frk-hairline);
  margin-top: 6px;
}
.colhead .c-name {
  grid-column: 1;
}
.files {
  list-style: none;
  margin: 0;
  padding: 0;
}
.files.list .file {
  position: relative;
  min-height: 36px;
  padding: 4px 12px 4px 40px;
  border-bottom: 1px solid var(--frk-hairline);
  cursor: pointer;
}
.files.list .kind {
  position: absolute;
  left: 12px;
  top: 8px;
}
.files .file:hover {
  background: var(--frk-hover);
}
.files .file.on {
  background: var(--frk-select);
}
.files .file.open {
  box-shadow: inset 3px 0 0 var(--frk-registered);
}
.kind {
  width: 22px;
  height: 22px;
  fill: currentColor;
  color: var(--frk-ink-muted);
  flex: none;
}
.c-name {
  min-width: 0;
  display: flex;
  flex-direction: column;
}
.fname {
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.c-labels {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  min-width: 0;
}
.chip {
  max-width: 100%;
  padding: 0 6px;
  border: 1px solid var(--frk-hairline);
  border-radius: 10px;
  font-size: 12px;
  line-height: 18px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  background: var(--frk-paper);
}
.c-size,
.c-date,
.c-sent {
  font-size: 12px;
  color: var(--frk-ink-muted);
  white-space: nowrap;
}
.c-from {
  font-size: 13px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.c-sent {
  text-align: right;
}
.files.grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 10px;
  padding: 12px;
}
.files.grid .file {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-frame);
  cursor: pointer;
  min-width: 0;
  position: relative;
}
.files.grid .kind {
  width: 40px;
  height: 40px;
}
.files.grid .fname {
  white-space: normal;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow-wrap: anywhere;
}
.files.grid .sub {
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.files.grid .c-sent {
  position: absolute;
  top: 6px;
  right: 8px;
}
.files.grid .file.on {
  border-color: var(--frk-registered);
}
.more {
  padding: 8px 12px;
}
.morebtn {
  all: unset;
  cursor: pointer;
  padding: 4px 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  color: var(--frk-registered);
}
.morebtn:disabled {
  color: var(--frk-ink-muted);
  cursor: default;
}
.foot {
  margin: 4px 12px 16px;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
@media (max-width: 1100px) {
  .colhead,
  .files.list .file {
    grid-template-columns: minmax(120px, 2fr) minmax(70px, 1.2fr) 56px 90px 40px;
  }
  .c-from {
    display: none;
  }
}
@media (max-width: 600px) {
  .colhead,
  .files.list .file {
    grid-template-columns: minmax(0, 1fr) auto auto;
  }
  .c-labels,
  .c-size,
  .colhead .c-labels,
  .colhead .c-size {
    display: none;
  }
  .files.list .file {
    min-height: 44px;
  }
}
</style>
