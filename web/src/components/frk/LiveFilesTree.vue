<script setup lang="ts">
// The left pane of the Files place (docs/spec/15 §11): the root switcher and the directories of the chosen root as an ARIA tree, read
// one level at a time. Counts are the scope's: a directory that the scope left with no files is dimmed and kept, so the tree stays whole.
import { computed, nextTick, ref, watch } from 'vue'
import { mdiChevronDown, mdiChevronRight, mdiFolderOpenOutline, mdiFolderOutline } from '@mdi/js'
import { describe } from '@/api/problems'
import type { Files } from '@/composables/useFiles'
import { dirLabel, filesText, pathKey, ROOTS, rootLabel, type FileRoot } from '@/files/state'
import { treeKey } from '@/files/treeKeys'

const props = defineProps<{ f: Files }>()
const emit = defineEmits<{ open: [path: string[]]; root: [root: FileRoot]; help: [page: string] }>()

const root = computed(() => props.f.state.value.root)
const current = computed(() => pathKey(props.f.state.value.path))
const rows = computed(() => props.f.rows.value)
/** The row that takes the Tab key: the one that was last focused, or the open directory, or the first. */
const focused = ref<string | null>(null)
const focusKey = computed(() => {
  const keys = rows.value.map((r) => r.key)
  if (focused.value !== null && keys.includes(focused.value)) return focused.value
  return keys.includes(current.value) ? current.value : (keys[0] ?? null)
})
const tree = ref<HTMLElement>()

const fmt = (n: number) => n.toLocaleString('en')
const nameOf = (r: (typeof rows.value)[number]) => dirLabel(root.value, r.dir)
const labelOf = (r: (typeof rows.value)[number]) =>
  `${nameOf(r)}, ${r.dir.files === 0 ? 'no files in this scope' : filesText(r.dir.files)}${r.expandable ? (r.expanded ? ', open' : ', closed') : ''}`
/** A label tree with no label in it: only the files that carry none, or nothing at all. */
const emptyLabels = computed(() => root.value === 'label' && props.f.rootLoaded.value && !(props.f.nodes.value['']?.dirs ?? []).some((d) => !d.pseudo))
const firstLoad = computed(() => !props.f.rootLoaded.value && !props.f.treeError.value)

async function focusRow(key: string) {
  focused.value = key
  await nextTick()
  tree.value?.querySelector<HTMLElement>(`[data-key="${CSS.escape(key)}"]`)?.focus()
}

function onKey(e: KeyboardEvent) {
  if (e.altKey || e.ctrlKey || e.metaKey) return
  const a = treeKey(rows.value, focusKey.value, e.key)
  if (a.type === 'none') return
  e.preventDefault()
  const row = rows.value.find((r) => r.key === a.key)
  if (a.type === 'focus') void focusRow(a.key)
  else if (a.type === 'expand' && row) void props.f.toggleDir(row.dir.path, true)
  else if (a.type === 'collapse' && row) void props.f.toggleDir(row.dir.path, false)
  else if (a.type === 'open' && row) emit('open', row.dir.path)
}

function click(r: (typeof rows.value)[number]) {
  focused.value = r.key
  if (r.expandable && !r.expanded) void props.f.toggleDir(r.dir.path, true)
  emit('open', r.dir.path)
}
function chevron(r: (typeof rows.value)[number]) {
  focused.value = r.key
  void props.f.toggleDir(r.dir.path)
}

// A new root starts with no remembered row.
watch(root, () => (focused.value = null))
</script>

<template>
  <nav class="treepane" aria-label="Directories">
    <div class="roots" role="group" aria-label="Show files by">
      <button v-for="r in ROOTS" :key="r.id" type="button" class="root" :aria-pressed="root === r.id" :title="r.hint" @click="emit('root', r.id)">{{ r.label }}</button>
    </div>

    <p v-if="firstLoad" class="msg" role="status">Loading the directories…</p>
    <p v-else-if="f.treeError.value" class="msg bad" role="alert">
      {{ describe(f.treeError.value) }} <button type="button" class="link" @click="f.refresh()">Try again</button>
    </p>
    <div v-if="emptyLabels" class="msg empty">
      <p>The label tree is empty: ask an AI to label mail, or tag mail yourself.</p>
      <button type="button" class="link" @click="emit('help', 'ai-agents')">How an AI fills it</button>
    </div>

    <ul ref="tree" class="tree" role="tree" :aria-label="`${rootLabel(root)} directories`" :aria-busy="f.treeLoading.value" @keydown="onKey">
      <li
        v-for="r in rows"
        :key="r.key"
        role="treeitem"
        class="item"
        :class="{ on: r.key === current, dim: r.dir.files === 0, pseudo: r.dir.pseudo }"
        :data-key="r.key"
        :aria-level="r.level"
        :aria-setsize="r.size"
        :aria-posinset="r.pos"
        :aria-expanded="r.expandable ? r.expanded : undefined"
        :aria-selected="r.key === current"
        :aria-label="labelOf(r)"
        :tabindex="r.key === focusKey ? 0 : -1"
        :style="{ paddingLeft: `${4 + (r.level - 1) * 14}px` }"
        @click="click(r)"
        @focus="focused = r.key"
      >
        <span class="chev" aria-hidden="true" @click.stop="chevron(r)">
          <svg v-if="r.expandable" viewBox="0 0 24 24"><path :d="r.expanded ? mdiChevronDown : mdiChevronRight" /></svg>
        </span>
        <svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path :d="r.key === current ? mdiFolderOpenOutline : mdiFolderOutline" /></svg>
        <span class="name" aria-hidden="true">{{ nameOf(r) }}</span>
        <span class="n tnum" aria-hidden="true">{{ fmt(r.dir.files) }}</span>
      </li>
    </ul>
    <p v-if="!rows.length && f.rootLoaded.value && !emptyLabels" class="msg">Nothing here has a file yet.</p>
  </nav>
</template>

<style scoped>
.treepane {
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
  overflow: auto;
  padding: 8px;
  box-sizing: border-box;
  background: var(--frk-frame);
}
.roots {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-bottom: 8px;
}
.root {
  all: unset;
  box-sizing: border-box;
  padding: 0 10px;
  min-height: 28px;
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  font-size: 13px;
}
.root:hover {
  background: var(--frk-hover);
}
.root[aria-pressed='true'] {
  background: var(--frk-select);
  border-color: var(--frk-registered);
  font-weight: 600;
}
.root:focus-visible,
.link:focus-visible,
.item:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.tree {
  list-style: none;
  margin: 0;
  padding: 0;
}
.item {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 30px;
  padding-right: 8px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  position: relative;
}
.item:hover {
  background: var(--frk-hover);
}
.item.on {
  background: var(--frk-select);
  font-weight: 600;
}
.item.on::before {
  content: '';
  position: absolute;
  left: 0;
  top: 6px;
  bottom: 6px;
  width: 2px;
  border-radius: var(--frk-radius-mark);
  background: var(--frk-registered);
}
.item.pseudo {
  margin-top: 6px;
  border-top: 1px solid var(--frk-hairline);
  border-radius: 0 0 var(--frk-radius-control) var(--frk-radius-control);
}
.item.dim .name {
  color: var(--frk-ink-muted);
  font-style: italic;
}
.chev {
  flex: none;
  width: 18px;
  height: 18px;
  display: grid;
  place-items: center;
}
.chev svg,
.ic {
  width: 18px;
  height: 18px;
  fill: currentColor;
  flex: none;
}
.ic {
  color: var(--frk-ink-muted);
}
.name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.n {
  flex: none;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.msg {
  margin: 8px 4px;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.msg p {
  margin: 0 0 4px;
}
.bad {
  color: var(--frk-franked);
}
.link {
  all: unset;
  cursor: pointer;
  color: var(--frk-registered);
  text-decoration: underline;
}
</style>
