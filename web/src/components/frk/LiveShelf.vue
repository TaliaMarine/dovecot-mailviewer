<script setup lang="ts">
// The attachment shelf (docs/spec/06 §7): every attachment of the mail a query selects, each file listed once however often it was
// sent ("sent 7 times in 4 conversations"), as a table or a gallery, with facets. The server scopes it through the search planner, so
// files of ignored mail are not here. A file is downloaded with the reader's own endpoint. Only pictures that cannot run are drawn
// (PNG, JPEG, GIF, WebP); an SVG is never drawn, and a PDF is opened, not rendered.
import { onMounted, ref } from 'vue'
import { describe } from '@/api/problems'
import {
  canThumbnail, downloadHref, KIND_LABELS, sentText, SIZE_LABELS, sizeText, useShelf, type ShelfFacet, type ShelfFilter, type ShelfItem, type ShelfMessage,
} from '@/composables/useShelf'

const emit = defineEmits<{ jump: [messageId: string] }>()
const s = useShelf()
// Top-level refs, so the template unwraps them.
const queryText = s.query
const nameText = s.name
const sortBy = s.sort
const view = s.view
const filter = s.filter
const facets = s.facets

const fmt = (n: number) => n.toLocaleString('en')
const day = (iso: string) => new Date(iso).toLocaleDateString('en', { year: 'numeric', month: 'short', day: 'numeric' })
const actionLabel = (it: Pick<ShelfItem, 'kind'>) => (it.kind === 'pdf' ? 'Open' : 'Download')
const showLabel = (key: 'kind' | 'size', k: string) => (key === 'kind' ? KIND_LABELS[k] : SIZE_LABELS[k]) ?? k
const badImages = ref(new Set<string>())

const groups: { key: keyof ShelfFilter; title: string; values: () => ShelfFacet[]; label: (k: string) => string }[] = [
  { key: 'kind', title: 'Type', values: () => facets.value.kinds, label: (k) => showLabel('kind', k) },
  { key: 'ext', title: 'Extension', values: () => facets.value.exts, label: (k) => `.${k}` },
  { key: 'size', title: 'Size', values: () => facets.value.sizes, label: (k) => showLabel('size', k) },
  { key: 'sender', title: 'Sender', values: () => facets.value.senders, label: (k) => k },
  { key: 'year', title: 'Year', values: () => facets.value.years, label: (k) => k },
]
const chosen = (key: keyof ShelfFilter, k: string) => String(filter.value[key] ?? '') === k
const choose = (key: keyof ShelfFilter, k: string) => void s.toggle(key, (key === 'year' ? Number(k) : k) as never)

function switchView(v: 'table' | 'gallery') {
  if (view.value === v) return
  view.value = v
  void s.load()
}
const open = (m: Pick<ShelfMessage, 'message_id'>) => {
  if (m.message_id) emit('jump', m.message_id)
}
onMounted(() => void s.load())
defineExpose({ reload: s.load })
</script>

<template>
  <section class="shelf" aria-label="Attachments">
    <header class="head">
      <h1>Attachments</h1>
      <div class="seg words" role="group" aria-label="Show files as">
        <button type="button" :aria-pressed="view === 'table'" @click="switchView('table')">Table</button>
        <button type="button" :aria-pressed="view === 'gallery'" @click="switchView('gallery')">Gallery</button>
      </div>
    </header>

    <form class="controls" role="search" @submit.prevent="s.load()">
      <label class="field grow">
        <span class="sr-only">Which mail, in the search language</span>
        <input v-model="queryText" type="search" placeholder="Which mail? For example from:alice ext:pdf newer:1y" autocomplete="off" spellcheck="false" maxlength="500" />
      </label>
      <label class="field">
        <span class="sr-only">Part of the file name</span>
        <input v-model="nameText" type="search" placeholder="File name" autocomplete="off" spellcheck="false" maxlength="100" />
      </label>
      <label class="field">
        <span class="sr-only">Order</span>
        <select v-model="sortBy" @change="s.load()">
          <option value="recent">Latest first</option>
          <option value="size">Largest first</option>
          <option value="copies">Sent most often</option>
        </select>
      </label>
      <button type="submit" class="go">Show</button>
    </form>

    <div class="status">
      <p class="count tnum" aria-live="polite">
        <template v-if="s.loading.value && !s.items.value.length">Loading…</template>
        <template v-else>{{ fmt(s.total.value) }} {{ s.total.value === 1 ? 'file' : 'files' }}</template>
      </p>
      <button v-if="s.filtered()" type="button" class="link" @click="s.clearFilters()">Clear filters</button>
    </div>
    <p v-if="s.pending.value" class="notice" role="status">
      The attachments of {{ fmt(s.pending.value) }} {{ s.pending.value === 1 ? 'message are' : 'messages are' }} still being read, so some files are not here yet.
    </p>
    <p v-if="s.error.value" class="problem" role="alert">{{ s.error.value.status === 400 && s.error.value.detail ? s.error.value.detail : describe(s.error.value) }} <button type="button" class="link" @click="s.load()">Try again</button></p>

    <div class="body">
      <nav class="facets" aria-label="Filters">
        <section v-for="g in groups" v-show="g.values().length" :key="g.key">
          <h2>{{ g.title }}</h2>
          <ul>
            <li v-for="v in g.values()" :key="v.key">
              <button type="button" class="item" :aria-pressed="chosen(g.key, v.key)" @click="choose(g.key, v.key)">
                <span class="lbl">{{ g.label(v.key) }}</span>
                <span class="n tnum">{{ fmt(v.count) }}</span>
              </button>
            </li>
          </ul>
        </section>
        <p class="note">Each count leaves out the filter it names. Files are counted once, however often they were sent.</p>
      </nav>

      <div class="results">
        <p v-if="!s.loading.value && !s.error.value && !s.items.value.length" class="empty">No attachment matches. Clear a filter, or widen the search.</p>

        <table v-if="view === 'table' && s.items.value.length" class="table">
          <caption class="sr-only">Attachments, each file once</caption>
          <thead>
            <tr><th scope="col">File</th><th scope="col">Type</th><th scope="col" class="r">Size</th><th scope="col">Sent</th><th scope="col">Last sent</th><th scope="col"><span class="sr-only">Actions</span></th></tr>
          </thead>
          <tbody>
            <tr v-for="it in s.items.value" :key="it.sha256">
              <th scope="row" class="file">
                <span class="fname" :title="it.other_names.length ? `Also sent as ${it.other_names.join(', ')}` : undefined">{{ it.filename }}</span>
                <span v-if="it.other_names.length" class="muted"> and {{ it.other_names.length }} other {{ it.other_names.length === 1 ? 'name' : 'names' }}</span>
                <span class="subj">{{ it.latest.subject }} · {{ it.latest.from.name || it.latest.from.address }}</span>
              </th>
              <td>{{ showLabel('kind', it.kind).replace(/s$/, '') }}</td>
              <td class="r tnum">{{ sizeText(it.size_bytes) }}</td>
              <td>{{ sentText(it.copies, it.threads) }}</td>
              <td class="tnum">{{ day(it.last_at) }}</td>
              <td class="acts">
                <a v-if="downloadHref(it.latest)" class="act" :href="downloadHref(it.latest)!" :target="it.kind === 'pdf' ? '_blank' : undefined" rel="noopener" :download="it.kind === 'pdf' ? undefined : it.filename">{{ actionLabel(it) }}<span class="sr-only"> {{ it.filename }}</span></a>
                <button v-if="it.latest.message_id" type="button" class="act" @click="open(it.latest)">Open message<span class="sr-only"> of {{ it.filename }}</span></button>
                <button type="button" class="act" @click="s.openCarriers(it)">All {{ fmt(it.copies) }} {{ it.copies === 1 ? 'message' : 'messages' }}<span class="sr-only"> that carried {{ it.filename }}</span></button>
              </td>
            </tr>
          </tbody>
        </table>

        <ul v-if="view === 'gallery' && s.items.value.length" class="gallery" aria-label="Attachments, each file once">
          <li v-for="it in s.items.value" :key="it.sha256" class="tile">
            <div class="thumb">
              <img
                v-if="canThumbnail(it) && !badImages.has(it.sha256)"
                :src="downloadHref(it.latest)!"
                alt=""
                loading="lazy"
                decoding="async"
                referrerpolicy="no-referrer"
                @error="badImages = new Set(badImages).add(it.sha256)"
              />
              <span v-else class="ext" aria-hidden="true">{{ it.ext ? `.${it.ext}` : '?' }}</span>
            </div>
            <p class="fname" :title="it.filename">{{ it.filename }}</p>
            <p class="muted">{{ sizeText(it.size_bytes) }} · {{ sentText(it.copies, it.threads) }}</p>
            <p class="acts">
              <a v-if="downloadHref(it.latest)" class="act" :href="downloadHref(it.latest)!" :target="it.kind === 'pdf' ? '_blank' : undefined" rel="noopener" :download="it.kind === 'pdf' ? undefined : it.filename">{{ actionLabel(it) }}<span class="sr-only"> {{ it.filename }}</span></a>
              <button v-if="it.latest.message_id" type="button" class="act" @click="open(it.latest)">Open message<span class="sr-only"> of {{ it.filename }}</span></button>
              <button type="button" class="act" @click="s.openCarriers(it)">All {{ fmt(it.copies) }}<span class="sr-only"> messages that carried {{ it.filename }}</span></button>
            </p>
          </li>
        </ul>

        <button v-if="s.next.value" type="button" class="more" :disabled="s.loading.value" @click="s.more()">Show more</button>
      </div>

      <aside v-if="s.carriersOf.value" class="carriers" aria-label="Messages that carried this file">
        <h2>{{ s.carriersOf.value.filename }}</h2>
        <p class="muted">{{ sentText(s.carriersOf.value.copies, s.carriersOf.value.threads) }}. Its SHA-256 starts {{ s.carriersOf.value.sha256.slice(0, 12) }}.</p>
        <p v-if="s.carriersError.value" class="problem" role="alert">{{ describe(s.carriersError.value) }}</p>
        <ul>
          <li v-for="m in s.carriers.value" :key="`${m.id}`">
            <span class="subj">{{ m.subject || '(no subject)' }}</span>
            <span class="muted">{{ m.from.name || m.from.address }} · {{ day(m.received_at) }} · as {{ m.filename }}</span>
            <span class="acts">
              <button v-if="m.message_id" type="button" class="act" @click="open(m)">Open message</button>
              <a v-if="downloadHref(m)" class="act" :href="downloadHref(m)!" rel="noopener">Download</a>
            </span>
          </li>
        </ul>
        <button type="button" class="link" @click="s.closeCarriers()">Close this list</button>
      </aside>
    </div>
  </section>
</template>

<style scoped>
.shelf {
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
  gap: 12px;
  padding: 12px 16px 4px;
}
h1 {
  margin: 0;
  font-size: 16px;
}
h2 {
  margin: 14px 4px 4px;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--frk-ink-muted);
}
.controls {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding: 4px 16px 8px;
}
.field input,
.field select {
  height: 30px;
  box-sizing: border-box;
  padding: 0 8px;
  font: inherit;
  color: inherit;
  background: var(--frk-paper);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
}
.field.grow {
  flex: 1 1 260px;
}
.field.grow input {
  width: 100%;
}
.field input:focus-visible,
.field select:focus-visible,
.go:focus-visible,
.act:focus-visible,
.item:focus-visible,
.link:focus-visible,
.more:focus-visible,
.seg button:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.go {
  height: 30px;
  padding: 0 14px;
  font: inherit;
  cursor: pointer;
  color: var(--frk-on-accent);
  background: var(--frk-registered);
  border: 0;
  border-radius: var(--frk-radius-control);
}
.status {
  display: flex;
  align-items: baseline;
  gap: 12px;
  padding: 0 16px;
}
.count {
  margin: 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.notice,
.problem {
  margin: 4px 16px;
  font-size: 13px;
}
.notice {
  color: var(--frk-pending);
}
.problem {
  color: var(--frk-franked);
}
.body {
  flex: 1;
  min-height: 0;
  display: flex;
  border-top: 1px solid var(--frk-hairline);
  margin-top: 6px;
}
.facets {
  flex: none;
  width: 220px;
  overflow-y: auto;
  padding: 4px 8px 16px;
  background: var(--frk-frame);
}
.facets ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.item {
  all: unset;
  box-sizing: border-box;
  width: 100%;
  display: flex;
  gap: 8px;
  min-height: 26px;
  align-items: center;
  padding: 0 8px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
}
.item:hover {
  background: var(--frk-hover);
}
.item[aria-pressed='true'] {
  background: var(--frk-select);
  font-weight: 600;
}
.lbl {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.n {
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.note,
.muted,
.empty {
  color: var(--frk-ink-muted);
}
.note {
  margin: 12px 4px;
  font-size: 12px;
}
.results {
  flex: 1;
  min-width: 0;
  overflow: auto;
  padding: 8px 16px 24px;
}
.empty {
  padding: 16px 0;
}
.table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}
.table th,
.table td {
  padding: 6px 8px;
  text-align: left;
  vertical-align: top;
  border-bottom: 1px solid var(--frk-hairline);
}
.table thead th {
  font-size: 11px;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: var(--frk-ink-muted);
}
.table .r {
  text-align: right;
}
.file {
  font-weight: 400;
  max-width: 360px;
}
.fname {
  font-weight: 600;
  overflow-wrap: anywhere;
}
.subj {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  margin: 0;
}
.act {
  all: unset;
  cursor: pointer;
  font-size: 13px;
  color: var(--frk-registered);
  text-decoration: underline;
}
.gallery {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(170px, 1fr));
  gap: 12px;
}
.tile {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-frame);
  min-width: 0;
}
.tile p {
  margin: 0;
  font-size: 12px;
}
.tile .fname {
  font-size: 13px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.thumb {
  height: 110px;
  display: grid;
  place-items: center;
  overflow: hidden;
  border-radius: var(--frk-radius-mark);
  background: var(--frk-paper);
}
.thumb img {
  max-width: 100%;
  max-height: 110px;
  object-fit: contain;
}
.ext {
  font-size: 22px;
  font-weight: 700;
  color: var(--frk-ink-muted);
}
.more,
.link {
  all: unset;
  cursor: pointer;
  margin: 12px 0;
  color: var(--frk-registered);
  text-decoration: underline;
}
.carriers {
  flex: none;
  width: 320px;
  overflow-y: auto;
  padding: 8px 16px 16px;
  border-left: 1px solid var(--frk-hairline);
}
.carriers h2 {
  margin-top: 8px;
  font-size: 14px;
  letter-spacing: 0;
  text-transform: none;
  color: var(--frk-ink);
  overflow-wrap: anywhere;
}
.carriers ul {
  list-style: none;
  margin: 8px 0;
  padding: 0;
}
.carriers li {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 6px 0;
  border-bottom: 1px solid var(--frk-hairline);
  font-size: 13px;
}
.carriers .subj {
  color: var(--frk-ink);
  font-size: 13px;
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
@media (max-width: 900px) {
  .body {
    flex-direction: column;
    overflow-y: auto;
  }
  .facets {
    width: auto;
    max-height: 180px;
  }
  .carriers {
    width: auto;
    border-left: 0;
    border-top: 1px solid var(--frk-hairline);
  }
  .file {
    max-width: none;
  }
}
</style>
