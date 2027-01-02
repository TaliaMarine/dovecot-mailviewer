<script setup lang="ts">
// One attachment, shown inline (docs/spec/15 §6). It picks how from the declared type AND the name (preview/kinds.ts): a
// picture in the browser, a PDF in the sandboxed PDF host, text as text, and for everything else a card. Whatever the file is,
// there is a Download button, and a Text tab with what the server read out of it (its text layer, its words, or OCR), or the
// reason there is none. The file browser and the reader both use this component.
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import {
  mdiAlertOutline, mdiDownload, mdiFileCodeOutline, mdiFileDocumentOutline, mdiFileExcelOutline, mdiFileImageOutline, mdiFileMusicOutline, mdiFileOutline, mdiFilePdfBox,
  mdiFilePowerpointOutline, mdiFileTableOutline, mdiFileWordOutline, mdiFolderZipOutline,
} from '@mdi/js'
import { sizeText } from '@/composables/useShelf'
import { attachmentUrl, failureWords, fetchExtractedText, fetchText, type ExtractedText } from '@/preview/fetching'
import { capFor, cardText, chooseKind, TEXT_SHOWN } from '@/preview/kinds'
import LiveImageView from './LiveImageView.vue'
import LivePdfView from './LivePdfView.vue'
import LiveTextView from './LiveTextView.vue'

const props = defineProps<{ messageId: string; index: number; filename: string; mime: string; size: number }>()
defineSlots<{ actions?: () => unknown }>()

const choice = computed(() => chooseKind({ mime: props.mime, filename: props.filename, size: props.size }))
const href = computed(() => attachmentUrl(props.messageId, props.index))
const tab = ref<'preview' | 'text'>('preview')
const ids = { tabs: useId(), preview: useId(), text: useId() }

// The file as text, for text and tables.
const own = ref<{ state: 'loading' | 'ready' | 'error'; text: string; truncated: boolean; problem: string }>({ state: 'loading', text: '', truncated: false, problem: '' })
// The text the server read, for everything else.
const read = ref<{ state: 'idle' | 'loading' | 'ready' | 'error'; value: ExtractedText | null; problem: string }>({ state: 'idle', value: null, problem: '' })
/** A visual view that failed by itself (a broken picture): the person is told there, and the tabs and download stay. */
const viewFailed = ref(false)

let abort: AbortController | null = null

const hasTextTab = computed(() => choice.value.kind !== 'text' && choice.value.kind !== 'table')
const previewLabel = computed(() => (choice.value.kind === 'card' ? 'Details' : choice.value.kind === 'text' || choice.value.kind === 'table' ? 'Text' : 'Preview'))

function start() {
  abort?.abort()
  abort = new AbortController()
  tab.value = 'preview'
  viewFailed.value = false
  read.value = { state: 'idle', value: null, problem: '' }
  own.value = { state: 'loading', text: '', truncated: false, problem: '' }
  const k = choice.value.kind
  if (k === 'text' || k === 'table') {
    const signal = abort.signal
    fetchText(href.value, TEXT_SHOWN, signal).then(
      (r) => (own.value = { state: 'ready', text: r.text, truncated: r.truncated, problem: '' }),
      (e) => (e as { name?: string }).name !== 'AbortError' && (own.value = { state: 'error', text: '', truncated: false, problem: failureWords(e) }),
    )
  }
}
watch(() => [props.messageId, props.index, props.mime, props.filename, props.size], start, { immediate: true })
onBeforeUnmount(() => abort?.abort())

async function loadRead() {
  if (read.value.state !== 'idle') return
  read.value = { state: 'loading', value: null, problem: '' }
  const signal = abort?.signal
  try {
    read.value = { state: 'ready', value: await fetchExtractedText(props.messageId, props.index, signal), problem: '' }
  } catch (e) {
    if ((e as { name?: string }).name !== 'AbortError') read.value = { state: 'error', value: null, problem: failureWords(e) }
  }
}
function show(t: 'preview' | 'text') {
  tab.value = t
  if (t === 'text') void loadRead()
}
/** The tab list works like any: arrows move between the tabs and choose them. */
function onTabKey(e: KeyboardEvent) {
  if (!hasTextTab.value) return
  if (e.key === 'ArrowRight' || e.key === 'ArrowLeft' || e.key === 'Home' || e.key === 'End') {
    e.preventDefault()
    const to = e.key === 'End' || (e.key === 'ArrowRight' && tab.value === 'preview') ? 'text' : 'preview'
    show(to)
    document.getElementById(`${ids.tabs}-${to}`)?.focus()
  }
}

const icon = computed(() => {
  const { kind, ext, reason } = choice.value
  if (reason === 'risky' || reason === 'mismatch') return mdiAlertOutline
  if (kind === 'pdf') return mdiFilePdfBox
  if (kind === 'image' || ext === 'svg') return mdiFileImageOutline
  if (kind === 'table' || ['xls', 'xlsx', 'ods'].includes(ext)) return ['xls', 'xlsx', 'ods'].includes(ext) ? mdiFileExcelOutline : mdiFileTableOutline
  if (['doc', 'docx', 'odt', 'rtf'].includes(ext)) return mdiFileWordOutline
  if (['ppt', 'pptx', 'odp'].includes(ext)) return mdiFilePowerpointOutline
  if (reason === 'archive') return mdiFolderZipOutline
  if (reason === 'media') return mdiFileMusicOutline
  if (kind === 'text' || reason === 'html') return mdiFileCodeOutline
  return reason === 'office' ? mdiFileDocumentOutline : mdiFileOutline
})
const warn = computed(() => choice.value.reason === 'risky' || choice.value.reason === 'mismatch')
/** Where the text came from, in a line. */
function provenance(v: ExtractedText): string {
  const how = v.source === 'ocr' ? 'Read from the picture by OCR' : 'The text of the file'
  return [v.lang ? `${how} (${v.lang})` : how, v.note].filter(Boolean).join(' · ')
}
const mimeText = computed(() => props.mime.split(';', 1)[0]!.trim() || 'unknown type')
</script>

<template>
  <section class="preview" :aria-label="`Preview of ${filename}`" :aria-busy="own.state === 'loading' && !hasTextTab">
    <header class="head">
      <svg class="ico" :class="{ warn }" viewBox="0 0 24 24" aria-hidden="true"><path :d="icon" /></svg>
      <div class="id">
        <p class="name" dir="auto">{{ filename || '(no name)' }}</p>
        <p class="meta tnum">{{ choice.label }} · {{ sizeText(size) }}<span v-if="warn" class="badge">Risky file</span></p>
      </div>
      <div class="acts">
        <slot name="actions" />
        <a class="pbtn" :href="href" :download="filename || true">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiDownload" /></svg>
          Download
        </a>
      </div>
    </header>

    <div v-if="hasTextTab" :id="ids.tabs" class="tabs" role="tablist" aria-label="View" @keydown="onTabKey">
      <button :id="`${ids.tabs}-preview`" type="button" role="tab" class="tab" :aria-selected="tab === 'preview'" :aria-controls="ids.preview" :tabindex="tab === 'preview' ? 0 : -1" @click="show('preview')">
        {{ previewLabel }}
      </button>
      <button :id="`${ids.tabs}-text`" type="button" role="tab" class="tab" :aria-selected="tab === 'text'" :aria-controls="ids.text" :tabindex="tab === 'text' ? 0 : -1" @click="show('text')">Text</button>
    </div>

    <div v-show="tab === 'preview'" :id="ids.preview" class="body" :role="hasTextTab ? 'tabpanel' : undefined" :aria-labelledby="hasTextTab ? `${ids.tabs}-preview` : undefined">
      <LiveImageView v-if="choice.kind === 'image'" :key="href" :src="href" :name="filename" @failed="viewFailed = true" />
      <LivePdfView v-else-if="choice.kind === 'pdf'" :key="href" :message-id="messageId" :index="index" :filename="filename" />
      <template v-else-if="choice.kind === 'text' || choice.kind === 'table'">
        <p v-if="own.state === 'loading'" class="pmsg" role="status">Loading the text…</p>
        <p v-else-if="own.state === 'error'" class="pmsg bad" role="alert">{{ own.problem }}</p>
        <LiveTextView v-else :text="own.text" :truncated="own.truncated" :delimiter="choice.delimiter" :label="filename" />
      </template>
      <div v-else class="card">
        <svg class="big" :class="{ warn }" viewBox="0 0 24 24" aria-hidden="true"><path :d="icon" /></svg>
        <dl class="facts">
          <dt>Name</dt><dd dir="auto">{{ filename || '(no name)' }}</dd>
          <dt>Type</dt><dd>{{ choice.label }} <span class="dim">(declared as {{ mimeText }})</span></dd>
          <dt>Size</dt><dd class="tnum">{{ sizeText(size) }}</dd>
        </dl>
        <p class="why" :class="{ warnbox: warn }" :role="warn ? 'alert' : undefined">{{ cardText(choice, size, capFor(choice.ext, mime)) }}</p>
      </div>
    </div>

    <div v-if="hasTextTab" v-show="tab === 'text'" :id="ids.text" class="body" role="tabpanel" :aria-labelledby="`${ids.tabs}-text`">
      <p v-if="read.state === 'loading'" class="pmsg" role="status">Reading the text of this file…</p>
      <p v-else-if="read.state === 'error'" class="pmsg bad" role="alert">{{ read.problem }}</p>
      <template v-else-if="read.state === 'ready' && read.value">
        <p v-if="!read.value.text" class="pmsg" role="status">
          {{ read.value.note || 'No text could be read from this file.' }}
        </p>
        <template v-else>
          <p class="provenance" role="note">{{ provenance(read.value) }}</p>
          <LiveTextView :text="read.value.text" :truncated="read.value.truncated" :label="`Text of ${filename}`" />
        </template>
      </template>
    </div>
    <p v-if="viewFailed" class="sr-only" role="alert">This file could not be shown.</p>
  </section>
</template>

<style scoped src="./previewButtons.css"></style>
<style scoped>
.preview {
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
  background: var(--frk-paper);
  color: var(--frk-ink);
}
.head {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 14px;
  border-bottom: 1px solid var(--frk-hairline);
}
.ico {
  flex: none;
  width: 28px;
  height: 28px;
  fill: currentColor;
  color: var(--frk-ink-muted);
}
.ico.warn,
.big.warn {
  color: var(--frk-franked);
}
.id {
  flex: 1 1 auto;
  min-width: 0;
}
.name {
  margin: 0;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.meta {
  margin: 2px 0 0;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.badge {
  margin-left: 8px;
  padding: 0 6px;
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-mark);
  color: var(--frk-franked);
  font-weight: 600;
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  justify-content: flex-end;
}
a.pbtn {
  text-decoration: none;
}
.tabs {
  display: flex;
  gap: 2px;
  padding: 0 10px;
  border-bottom: 1px solid var(--frk-hairline);
}
.tab {
  all: unset;
  cursor: pointer;
  padding: 7px 12px;
  border-bottom: 2px solid transparent;
  color: var(--frk-ink-muted);
}
.tab[aria-selected='true'] {
  color: var(--frk-ink);
  border-bottom-color: var(--frk-registered);
  font-weight: 600;
}
.tab:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.body {
  flex: 1 1 auto;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: auto;
}
.body > * {
  flex: 1 1 auto;
  min-height: 0;
}
.body > .pmsg {
  flex: 0 0 auto;
  margin: 12px;
}
.card {
  flex: 0 0 auto;
  display: grid;
  gap: 12px;
  justify-items: start;
  padding: 20px 18px;
}
.big {
  width: 56px;
  height: 56px;
  fill: currentColor;
  color: var(--frk-ink-muted);
}
.facts {
  display: grid;
  grid-template-columns: max-content 1fr;
  gap: 4px 14px;
  margin: 0;
}
.facts dt {
  font-weight: 600;
}
.facts dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.dim,
.provenance {
  color: var(--frk-ink-muted);
}
.why {
  margin: 0;
  max-width: 64ch;
}
.warnbox {
  padding: 8px 12px;
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
  color: var(--frk-franked);
}
.provenance {
  flex: 0 0 auto;
  margin: 0;
  padding: 6px 12px;
  font-size: 12px;
}
</style>
