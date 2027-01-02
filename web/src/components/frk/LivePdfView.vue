<script setup lang="ts">
// A PDF, drawn by pdf.js inside the sandboxed preview host (web/pdf-host, docs/spec/15 §6.3). This component owns the frame and
// the controls; the host draws the pages. The bytes are fetched here, with the session, and handed over by postMessage: the
// frame has no origin, no cookies and no way to ask the server for anything of the person's.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { mdiArrowExpandHorizontal, mdiChevronDown, mdiChevronLeft, mdiChevronRight, mdiChevronUp, mdiMagnifyMinusOutline, mdiMagnifyPlusOutline } from '@mdi/js'
import { CAPS } from '@/preview/kinds'
import { attachmentUrl, failureWords, fetchBytes } from '@/preview/fetching'
import { command, fromFrame, HOST_ERROR_WORDS, PDF_HOST_SANDBOX, PDF_HOST_URL, stepZoom, type HostEvent, type HostKey } from '@/preview/pdfHost'

const props = defineProps<{ messageId: string; index: number; filename: string }>()
const emit = defineEmits<{ failed: []; loaded: [pages: number] }>()

const frame = ref<HTMLIFrameElement>()
const status = ref<'loading' | 'ready' | 'error'>('loading')
const problem = ref('')
const pages = ref(0)
const page = ref(1)
const zoom = ref(1)
const fitted = ref(true)
const worker = ref('')
const query = ref('')
const found = ref<{ count: number; at: number } | null>(null)
const announce = ref('')

let bytes: ArrayBuffer | null = null
let hostReady = false
let sent = false
let watchdog = 0
const abort = new AbortController()

const post = (msg: object, transfer: Transferable[] = []) => frame.value?.contentWindow?.postMessage(msg, '*', transfer)

function fail(text: string) {
  clearTimeout(watchdog)
  status.value = 'error'
  problem.value = text
  emit('failed')
}

/** A host that says nothing is as bad as one that says no: after this long the person is told, and can still download. */
function arm(ms: number, text: string) {
  clearTimeout(watchdog)
  watchdog = window.setTimeout(() => status.value === 'loading' && fail(text), ms)
}

/** A CSS colour the host can use, read from the app's token: the host has no access to the app's styles. */
function colourOf(token: string): string {
  const probe = document.createElement('span')
  probe.style.color = `var(${token})`
  probe.style.display = 'none'
  document.body.append(probe)
  const v = getComputedStyle(probe).color
  probe.remove()
  return v
}

function trySend() {
  if (!bytes || !hostReady || sent) return
  sent = true
  post(command.theme(colourOf('--frk-paper'), colourOf('--frk-ink'), colourOf('--frk-frame')))
  const b = bytes
  bytes = null
  post(command.load(b), [b]) // transferred: this side keeps nothing
  arm(60_000, HOST_ERROR_WORDS.failed)
}

function onEvent(e: HostEvent) {
  switch (e.type) {
    case 'ready':
      hostReady = true
      trySend()
      break
    case 'loaded':
      clearTimeout(watchdog)
      status.value = 'ready'
      pages.value = e.pages
      worker.value = e.worker
      page.value = 1
      announce.value = `Page 1 of ${e.pages}`
      emit('loaded', e.pages)
      break
    case 'page':
      page.value = e.n
      announce.value = `Page ${e.n} of ${pages.value}`
      break
    case 'zoom':
      zoom.value = e.zoom
      break
    case 'error':
      fail(HOST_ERROR_WORDS[e.reason])
      break
    case 'found':
      found.value = { count: e.count, at: e.at }
      announce.value = e.count ? `Match ${e.at} of ${e.count}` : 'No match'
      break
    case 'key':
      key(e.name)
      break
  }
}

function onMessage(event: MessageEvent) {
  const e = fromFrame(event, frame.value?.contentWindow)
  if (e) onEvent(e)
}

const goto = (n: number) => {
  if (!pages.value) return
  const to = Math.min(Math.max(Math.trunc(n) || 1, 1), pages.value)
  page.value = to
  post(command.goto(to))
}
function zoomTo(z: number) {
  fitted.value = false
  zoom.value = z
  post(command.zoom(z))
}
function fit() {
  fitted.value = true
  post(command.fit())
}
function key(name: HostKey) {
  if (status.value !== 'ready') return
  if (name === 'zoomIn') zoomTo(stepZoom(zoom.value, 1))
  else if (name === 'zoomOut') zoomTo(stepZoom(zoom.value, -1))
  else if (name === 'fit') fit()
  else if (name === 'next') goto(page.value + 1)
  else goto(page.value - 1)
}
/** + - 0 and n p work from anywhere in the viewer except while typing in its boxes. */
function onKeydown(e: KeyboardEvent) {
  if (e.ctrlKey || e.metaKey || e.altKey || (e.target instanceof HTMLInputElement)) return
  const map: Record<string, HostKey> = { '+': 'zoomIn', '=': 'zoomIn', '-': 'zoomOut', '0': 'fit', n: 'next', p: 'prev' }
  const name = map[e.key]
  if (name) {
    e.preventDefault()
    key(name)
  }
}
function search(dir: 'first' | 'next' | 'prev') {
  if (status.value !== 'ready') return
  if (query.value.trim() === '') {
    found.value = null
    post(command.find('', 'first'))
    return
  }
  post(command.find(query.value, dir))
}

const zoomText = computed(() => `${Math.round(zoom.value * 100)}%`)
const foundText = computed(() => (found.value ? (found.value.count ? `${found.value.at} of ${found.value.count}` : 'No match') : ''))

onMounted(async () => {
  window.addEventListener('message', onMessage)
  arm(20_000, 'The PDF viewer did not start. Download the file to open it.')
  try {
    bytes = await fetchBytes(attachmentUrl(props.messageId, props.index), CAPS.pdf + 1024 * 1024, abort.signal)
  } catch (e) {
    if ((e as { name?: string }).name !== 'AbortError') fail(failureWords(e))
    return
  }
  trySend()
})
onBeforeUnmount(() => {
  window.removeEventListener('message', onMessage)
  clearTimeout(watchdog)
  abort.abort()
  bytes = null
})
</script>

<template>
  <div class="pdfview" @keydown="onKeydown">
    <div v-if="status === 'ready'" class="pbar" role="toolbar" aria-label="PDF controls">
      <button type="button" class="pbtn" aria-label="Previous page" :disabled="page <= 1" @click="goto(page - 1)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiChevronLeft" /></svg>
      </button>
      <label class="pg tnum">
        <span class="sr-only">Page number</span>
        <input type="number" :min="1" :max="pages" :value="page" @change="goto(Number(($event.target as HTMLInputElement).value))" />
        of {{ pages }}
      </label>
      <button type="button" class="pbtn" aria-label="Next page" :disabled="page >= pages" @click="goto(page + 1)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiChevronRight" /></svg>
      </button>
      <span class="sep" aria-hidden="true" />
      <button type="button" class="pbtn" aria-label="Zoom out (-)" @click="key('zoomOut')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnifyMinusOutline" /></svg>
      </button>
      <span class="zoom tnum" aria-live="off">{{ zoomText }}</span>
      <button type="button" class="pbtn" aria-label="Zoom in (+)" @click="key('zoomIn')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnifyPlusOutline" /></svg>
      </button>
      <button type="button" class="pbtn" :aria-pressed="fitted" title="Fit the page to the width (0)" @click="fit()">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiArrowExpandHorizontal" /></svg>
        Fit width
      </button>
      <span class="sep" aria-hidden="true" />
      <form class="find" role="search" @submit.prevent="search('next')">
        <label><span class="sr-only">Find in this PDF</span><input v-model="query" type="search" placeholder="Find in PDF" maxlength="200" autocomplete="off" @input="found = null" /></label>
        <button type="submit" class="pbtn" aria-label="Find next" :disabled="!query.trim()">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiChevronDown" /></svg>
        </button>
        <button type="button" class="pbtn" aria-label="Find previous" :disabled="!query.trim()" @click="search('prev')">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiChevronUp" /></svg>
        </button>
        <span class="foundtext tnum">{{ foundText }}</span>
      </form>
    </div>

    <p v-if="status === 'error'" class="pmsg bad" role="alert">{{ problem }}</p>
    <p v-else-if="status === 'loading'" class="pmsg" role="status">Opening {{ filename }}…</p>
    <p class="sr-only" role="status" aria-live="polite">{{ announce }}</p>

    <!-- The frame is always in the page, so that it loads while the bytes are fetched. It has no origin (no allow-same-origin): it can
         run its own script and nothing else. -->
    <iframe
      v-show="status !== 'error'"
      ref="frame"
      class="host"
      :class="{ hidden: status !== 'ready' }"
      :title="`PDF: ${filename}`"
      :sandbox="PDF_HOST_SANDBOX"
      referrerpolicy="no-referrer"
      :src="PDF_HOST_URL"
    />
  </div>
</template>

<style scoped src="./previewButtons.css"></style>
<style scoped>
.pdfview {
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
}
.pdfview > .pmsg {
  margin: 12px;
}
.host {
  flex: 1 1 auto;
  width: 100%;
  min-height: 320px;
  border: 0;
  background: var(--frk-frame);
}
.host.hidden {
  height: 0;
  min-height: 0;
  flex: 0 0 0;
  visibility: hidden;
}
.pg,
.zoom,
.foundtext {
  font-size: 13px;
  white-space: nowrap;
}
.zoom {
  min-width: 3.4em;
  text-align: center;
}
.find {
  display: flex;
  align-items: center;
  gap: 4px;
}
.foundtext {
  color: var(--frk-ink-muted);
}
</style>
