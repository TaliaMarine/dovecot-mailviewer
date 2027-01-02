<script setup lang="ts">
// Help: the guides of docs/help, read here. An index of pages on the left (a list to choose from on a phone), a filter that looks through
// all of them, the page on the right. A search in an example has Copy and Try it; Try it closes Help and runs the search.
// `?help=search` in the address opens a page (LiveMailView keeps it in step), and `?` opens Help from the keyboard.
import { computed, nextTick, ref, useId } from 'vue'
import { mdiClose, mdiMagnify } from '@mdi/js'
import HelpDoc from './HelpDoc.vue'
import { filterPages, pageById, pages as allPages, wordsOf, type HelpPage } from '@/help/pages'

const props = withDefaults(defineProps<{ pages?: readonly HelpPage[] }>(), { pages: () => allPages })
const emit = defineEmits<{
  /** The page being read changed (for the address). */
  page: [id: string]
  /** Help closed. */
  close: []
  /** "Try it" was pressed on a search: Help has closed, and this is the search to run. */
  try: [query: string]
}>()

const dialog = ref<HTMLDialogElement>()
const title = ref<HTMLElement>()
const content = ref<HTMLElement>()
const titleId = useId()
const pickId = useId()
const statusId = useId()
const current = ref(props.pages[0]?.id ?? '')
const filter = ref('')

const page = computed(() => pageById(current.value, props.pages))
const words = computed(() => wordsOf(filter.value))
const matches = computed(() => filterPages(props.pages, filter.value))
const filtering = computed(() => words.value.length > 0)
/** The list of the phone's select: the matches, and the page being read even when it is not one of them. */
const choices = computed(() => {
  const list = filtering.value ? matches.value.map((m) => m.page) : props.pages
  const shown = page.value
  return shown && !list.includes(shown) ? [shown, ...list] : list
})
const status = computed(() => {
  if (!filtering.value) return ''
  const n = matches.value.length
  return n === 0 ? 'No page mentions that.' : `${n} ${n === 1 ? 'page mentions' : 'pages mention'} that.`
})
const neighbours = computed(() => {
  const i = props.pages.findIndex((p) => p.id === current.value)
  return { before: i > 0 ? props.pages[i - 1] : undefined, after: i >= 0 ? props.pages[i + 1] : undefined }
})

/** Opens Help at a page (the first when the name is not one) and at a section of it. */
async function show(id?: string, anchor = '') {
  const wanted = pageById(id, props.pages)
  if (wanted) current.value = wanted.id
  else if (!page.value) current.value = props.pages[0]?.id ?? ''
  filter.value = ''
  if (!dialog.value?.open) dialog.value?.showModal()
  emit('page', current.value)
  await arrive(anchor)
}

/** After a page is shown: to its section, or to its title so that a screen reader starts there. */
async function arrive(anchor: string) {
  await nextTick()
  if (content.value) content.value.scrollTop = 0
  const target = anchor ? document.getElementById(`help-${anchor}`) : null
  if (target) {
    target.scrollIntoView?.({ block: 'start' })
    target.focus({ preventScroll: true })
  } else title.value?.focus({ preventScroll: true })
}

async function go(id: string, anchor = '') {
  if (!pageById(id, props.pages)) return
  current.value = id
  emit('page', id)
  await arrive(anchor)
}

async function jump(anchor: string) {
  await arrive(anchor)
}

/** Help closes first, and then the search is run: the address loses `?help=` before it gains the search. */
let pendingTry = ''
function tryIt(query: string) {
  pendingTry = query
  dialog.value?.close()
}

function onClose() {
  emit('close')
  const query = pendingTry
  pendingTry = ''
  if (query) emit('try', query)
}

function close() {
  dialog.value?.close()
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="dlg" :aria-labelledby="titleId" aria-modal="true" @close="onClose">
    <header class="head">
      <h2 :id="titleId">Help</h2>
      <label class="filter">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnify" /></svg>
        <span class="sr-only">Filter the help pages</span>
        <input v-model="filter" type="search" placeholder="Search the help" autocomplete="off" spellcheck="false" :aria-describedby="statusId" />
      </label>
      <button type="button" class="close" aria-label="Close Help" @click="close">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
      </button>
    </header>
    <p :id="statusId" class="status" role="status" aria-live="polite" :class="{ none: filtering && !matches.length }">{{ status }}</p>

    <div class="body">
      <nav class="index" aria-label="Help pages">
        <ul>
          <li v-for="m in matches" :key="m.page.id">
            <button type="button" class="entry" :aria-current="m.page.id === current ? 'page' : undefined" @click="go(m.page.id)">
              <span class="name">{{ m.page.title }}</span>
              <span class="about">{{ filtering ? m.snippet : m.page.summary }}</span>
            </button>
          </li>
        </ul>
        <p v-if="filtering && !matches.length" class="nomatch">No page mentions “{{ filter.trim() }}”. Try fewer or shorter words.</p>
        <button type="button" class="keys" @click="go('palette-and-keys', 'keyboard-shortcuts')">Keyboard shortcuts</button>
      </nav>

      <div class="pick">
        <label :for="pickId">Page</label>
        <select :id="pickId" :value="current" @change="go(($event.target as HTMLSelectElement).value)">
          <option v-for="p in choices" :key="p.id" :value="p.id">{{ p.title }}</option>
        </select>
        <button type="button" class="keys" @click="go('palette-and-keys', 'keyboard-shortcuts')">Keyboard shortcuts</button>
      </div>

      <article v-if="page" ref="content" class="page" :aria-label="page.title">
        <h3 ref="title" tabindex="-1" class="ptitle">{{ page.title }}</h3>
        <p class="summary">{{ page.summary }}</p>
        <HelpDoc :blocks="page.blocks" :page="page.id" :words="words" @open="go" @jump="jump" @try="tryIt" />
        <nav v-if="neighbours.before || neighbours.after" class="turn" aria-label="Other pages">
          <button v-if="neighbours.before" type="button" class="act" @click="go(neighbours.before.id)">Previous: {{ neighbours.before.title }}</button>
          <span class="spacer" />
          <button v-if="neighbours.after" type="button" class="act" @click="go(neighbours.after.id)">Next: {{ neighbours.after.title }}</button>
        </nav>
      </article>
    </div>
  </dialog>
</template>

<style scoped>
.dlg {
  width: min(1080px, calc(100vw - 32px));
  height: min(800px, calc(100dvh - 32px));
  max-width: none;
  max-height: none;
  padding: 0;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
  overflow: hidden;
}
.dlg[open] {
  display: grid;
  grid-template-rows: auto auto minmax(0, 1fr);
}
.dlg::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
.head {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 14px 8px 20px;
}
h2 {
  margin: 0;
  font-size: 18px;
}
.filter {
  flex: 1;
  display: flex;
  align-items: center;
  gap: 6px;
  max-width: 520px;
  height: 34px;
  padding: 0 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink-muted);
}
.filter:focus-within {
  border-color: var(--frk-registered);
  outline: 2px solid color-mix(in srgb, var(--frk-registered) 35%, transparent);
  outline-offset: -1px;
}
.filter svg {
  flex: none;
  width: 18px;
  height: 18px;
  fill: currentColor;
}
.filter input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: 0;
  background: transparent;
  font: inherit;
  color: var(--frk-ink);
}
.filter input::placeholder {
  color: var(--frk-ink-muted);
}
.close {
  all: unset;
  margin-left: auto;
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  color: var(--frk-ink);
}
.close:hover {
  background: var(--frk-hover);
}
.close:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.close svg {
  width: 20px;
  height: 20px;
  fill: currentColor;
}
.status {
  margin: 0;
  padding: 0 20px 6px;
  min-height: 1.4em;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.body {
  display: grid;
  grid-template-columns: 270px minmax(0, 1fr);
  min-height: 0;
  border-top: 1px solid var(--frk-hairline);
}
.index {
  min-height: 0;
  overflow-y: auto;
  padding: 8px;
  border-right: 1px solid var(--frk-hairline);
  background: var(--frk-frame);
}
.index ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.entry {
  all: unset;
  box-sizing: border-box;
  display: block;
  width: 100%;
  padding: 8px 10px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.entry:hover {
  background: var(--frk-hover);
}
.entry[aria-current='page'] {
  background: var(--frk-select);
}
.entry:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.entry .name {
  display: block;
  font-weight: 600;
}
.entry .about {
  display: block;
  margin-top: 2px;
  font-size: 12.5px;
  line-height: 1.35;
  color: var(--frk-ink-muted);
  overflow-wrap: anywhere;
  display: -webkit-box;
  -webkit-line-clamp: 3;
  line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.nomatch {
  margin: 8px 10px;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.keys {
  margin: 8px 10px 4px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--frk-registered);
  font: inherit;
  font-size: 13px;
  text-decoration: underline;
  cursor: pointer;
}
.keys:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.pick {
  display: none;
}
.page {
  min-height: 0;
  overflow-y: auto;
  padding: 16px 28px 28px;
}
.ptitle {
  margin: 0;
  font-size: 24px;
  line-height: 1.2;
}
.ptitle:focus {
  outline: none;
}
.ptitle:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 4px;
}
.summary {
  margin: 6px 0 12px;
  color: var(--frk-ink-muted);
  font-size: 15px;
}
.turn {
  display: flex;
  gap: 8px;
  margin-top: 28px;
  padding-top: 14px;
  border-top: 1px solid var(--frk-hairline);
}
.spacer {
  flex: 1;
}
.act {
  min-height: 32px;
  padding: 0 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.act:hover {
  background: var(--frk-hover);
}
.act:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}
@media (max-width: 760px) {
  .dlg {
    width: calc(100vw - 16px);
    height: calc(100dvh - 16px);
  }
  .head {
    padding-left: 14px;
  }
  .body {
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: auto minmax(0, 1fr);
  }
  .index {
    display: none;
  }
  .pick {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px 14px;
    background: var(--frk-frame);
    border-bottom: 1px solid var(--frk-hairline);
  }
  .pick select {
    flex: 1;
    min-width: 0;
    height: 34px;
    border: 1px solid var(--frk-hairline);
    border-radius: var(--frk-radius-control);
    background: var(--frk-paper);
    color: var(--frk-ink);
    font: inherit;
  }
  .page {
    padding: 12px 14px 24px;
  }
}
</style>
