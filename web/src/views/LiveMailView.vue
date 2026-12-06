<script setup lang="ts">
// The real mail screen (P1): folders, the open folder newest first, and the open message, all read live from the
// user's Dovecot mailbox. Search, lenses, tags and the timeline arrive with the index (P2).
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { useRoute, useRouter } from 'vue-router'
import { useStorage } from '@vueuse/core'
import { mdiFormatAlignJustify, mdiFormatListText, mdiMagnify, mdiMenu, mdiThemeLightDark, mdiWeatherNight, mdiWhiteBalanceSunny, mdiRefresh } from '@mdi/js'
import FrkMessageList from '@/components/frk/FrkMessageList.vue'
import FrkResizer from '@/components/frk/FrkResizer.vue'
import FrkUserMenu from '@/components/frk/FrkUserMenu.vue'
import LiveReader from '@/components/frk/LiveReader.vue'
import LiveSidebar from '@/components/frk/LiveSidebar.vue'
import { useBoxSize } from '@/composables/useBoxSize'
import { useLiveMail, type LiveRow } from '@/composables/useLiveMail'
import { describe } from '@/api/problems'
import { useThemeMode } from '@/theme/useThemeMode'

const route = useRoute()
const router = useRouter()
const { smAndDown } = useDisplay()
const { mode, cycle } = useThemeMode()
const mail = useLiveMail()

const density = useStorage<'comfortable' | 'compact'>('frk.density', 'comfortable')
const sidebarWidth = useStorage('frk.w.sidebar', 272)
const listWidth = useStorage('frk.w.list', 520)
const sidebarOpen = useStorage('frk.sidebar.open', true)
const sidebarOverlay = ref(false)
const readerOpen = ref(false) // full-screen reader on phones

const mainEl = ref<HTMLElement>()
const { width: mainW } = useBoxSize(mainEl)
const listMax = computed(() => Math.max(420, mainW.value - 480 - 1))
const showSidebar = computed(() => !smAndDown.value && sidebarOpen.value)
const themeIcon = computed(() => (mode.value === 'system' ? mdiThemeLightDark : mode.value === 'light' ? mdiWhiteBalanceSunny : mdiWeatherNight))
const now = Date.now()

// The open folder and message live in the URL, so reload and back/forward restore them (12 §9).
function pushState() {
  void router.replace({ query: { ...route.query, f: mail.folder.value || undefined, m: mail.selectedId.value || undefined } })
}

async function open(name: string) {
  sidebarOverlay.value = false
  readerOpen.value = false
  await mail.openFolder(name)
  pushState()
}

async function choose(id: string | null, openReader = false) {
  if (openReader || smAndDown.value) readerOpen.value = id !== null
  await mail.select(id)
  pushState()
}

const selIndex = computed(() => mail.rows.value.findIndex((r) => r.id === mail.selectedId.value))

function move(delta: number) {
  const rows = mail.rows.value
  if (!rows.length) return
  const next = Math.min(rows.length - 1, Math.max(0, (selIndex.value < 0 ? (delta > 0 ? -1 : rows.length) : selIndex.value) + delta))
  void choose(rows[next]!.id)
}

function inField(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null
  return !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable || t.getAttribute('role') === 'separator')
}

function onKey(e: KeyboardEvent) {
  if (e.metaKey || e.ctrlKey || e.altKey || inField(e)) return
  switch (e.key) {
    case 'j':
    case 'ArrowDown':
      move(1)
      break
    case 'k':
    case 'ArrowUp':
      move(-1)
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
    default:
      return
  }
  e.preventDefault()
}

onMounted(async () => {
  window.addEventListener('keydown', onKey)
  await mail.loadMailboxes()
  if (mail.connectNeeded.value) return
  const wanted = typeof route.query.f === 'string' ? route.query.f : ''
  const known = mail.mailboxes.value.some((m) => m.name === wanted && m.selectable)
  await mail.openFolder(known ? wanted : mail.defaultFolder())
  const m = typeof route.query.m === 'string' ? route.query.m : ''
  if (m && !mail.connectNeeded.value) {
    if (smAndDown.value) readerOpen.value = true
    await mail.select(m)
  }
  pushState()
})
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

// The server says the mailbox needs (re)connecting: go to the page that does it, and come back here afterwards.
watch(mail.connectNeeded, (why) => {
  if (why) void router.replace({ name: 'connect', query: { return: route.fullPath, ...(why === 'failed' ? { reason: 'failed' } : {}) } })
})

const folderTitle = computed(() => mail.folder.value || 'Mail')
const status = computed(() => (mail.loadingList.value && !mail.rows.value.length ? 'Loading…' : `${mail.total.value.toLocaleString('en')} ${mail.total.value === 1 ? 'message' : 'messages'}`))
const isRead = (r: LiveRow) => r.seen
</script>

<template>
  <div class="frame">
    <header class="top">
      <button type="button" class="tool" :aria-label="smAndDown ? 'Open folders' : sidebarOpen ? 'Hide folders ([)' : 'Show folders ([)'" @click="smAndDown ? (sidebarOverlay = !sidebarOverlay) : (sidebarOpen = !sidebarOpen)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMenu" /></svg>
      </button>
      <span class="brand">Franking</span>
      <!-- Search needs the index, which is built in the next phase. It is shown so its place is clear, and disabled so it does not pretend. -->
      <div class="search" title="Search arrives with the mail index">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnify" /></svg>
        <input type="text" disabled aria-label="Search (not available yet)" placeholder="Search arrives with the mail index" />
      </div>
      <div class="tools">
        <button type="button" class="tool" :aria-label="`Theme: ${mode}. Press to change.`" :title="`Theme: ${mode}`" @click="cycle">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="themeIcon" /></svg>
        </button>
        <FrkUserMenu />
      </div>
    </header>

    <div class="body">
      <aside v-if="showSidebar" class="sidebar" :style="{ width: `${sidebarWidth}px` }">
        <LiveSidebar :mailboxes="mail.sorted.value" :current="mail.folder.value" @open="open" />
      </aside>
      <FrkResizer v-if="showSidebar" v-model="sidebarWidth" orientation="vertical" :min="200" :max="360" label="Resize folders" />
      <template v-if="smAndDown && sidebarOverlay">
        <div class="scrim" @click="sidebarOverlay = false" />
        <aside class="sidebar overlay"><LiveSidebar :mailboxes="mail.sorted.value" :current="mail.folder.value" @open="open" /></aside>
      </template>

      <main ref="mainEl" class="main">
        <section class="listpane" aria-label="Messages" :style="smAndDown ? { flex: 1 } : { width: `${Math.min(listWidth, listMax)}px`, flex: 'none' }">
          <div class="listhead">
            <h1 class="title">{{ folderTitle }}</h1>
            <span class="count tnum" aria-live="polite">{{ status }}</span>
            <span class="spacer" />
            <button type="button" class="tool small" aria-label="Reload this folder" title="Reload this folder" @click="open(mail.folder.value)">
              <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiRefresh" /></svg>
            </button>
            <div class="seg" role="group" aria-label="Row density">
              <button type="button" :aria-pressed="density === 'comfortable'" title="Comfortable rows" @click="density = 'comfortable'">
                <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFormatListText" /></svg><span class="sr-only">Comfortable rows</span>
              </button>
              <button type="button" :aria-pressed="density === 'compact'" title="Compact rows" @click="density = 'compact'">
                <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFormatAlignJustify" /></svg><span class="sr-only">Compact rows</span>
              </button>
            </div>
          </div>

          <div class="listbody">
            <p v-if="mail.listError.value" class="problem" role="alert">
              {{ describe(mail.listError.value) }}
              <button type="button" class="link" @click="open(mail.folder.value)">Retry now</button>
            </p>
            <p v-else-if="mail.mailboxesError.value" class="problem" role="alert">
              {{ describe(mail.mailboxesError.value) }}
              <button type="button" class="link" @click="mail.loadMailboxes()">Retry now</button>
            </p>
            <div v-else-if="!mail.loadingList.value && !mail.rows.value.length" class="empty">
              <p class="lead">This folder is empty.</p>
            </div>
            <FrkMessageList
              v-else
              :items="mail.rows.value"
              :selected-id="mail.selectedId.value"
              :density="density"
              :is-read="isRead"
              :reset-key="mail.folder.value"
              :now="now"
              @select="(r: LiveRow) => choose(r.id)"
              @open="(r: LiveRow) => choose(r.id, true)"
              @end="mail.loadMore()"
            />
          </div>
        </section>

        <FrkResizer v-if="!smAndDown" v-model="listWidth" orientation="vertical" :min="420" :max="listMax" label="Resize message list" />

        <section v-if="!smAndDown" class="readerpane" aria-label="Reader">
          <LiveReader :message="mail.message.value" :loading="mail.loadingMessage.value" :error="mail.messageError.value" :image-error="mail.imageError.value" :show-back="false" @load-images="mail.loadImages()" @trust-sender="(a) => mail.setSenderTrusted(a, true)" @forget-sender="(a) => mail.setSenderTrusted(a, false)" />
        </section>
        <section v-else-if="readerOpen && mail.selectedId.value" class="readerpane overlay" aria-label="Reader">
          <LiveReader :message="mail.message.value" :loading="mail.loadingMessage.value" :error="mail.messageError.value" :image-error="mail.imageError.value" :show-back="true" @back="readerOpen = false" @load-images="mail.loadImages()" @trust-sender="(a) => mail.setSenderTrusted(a, true)" @forget-sender="(a) => mail.setSenderTrusted(a, false)" />
        </section>
      </main>
    </div>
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
.search {
  flex: 1;
  max-width: 820px;
  display: flex;
  align-items: center;
  gap: 6px;
  height: 36px;
  padding: 0 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  color: var(--frk-ink-muted);
}
.search input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: 0;
  background: transparent;
  font: inherit;
  color: var(--frk-ink-muted);
}
.search input::placeholder {
  color: var(--frk-ink-muted);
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
  align-items: center;
  gap: 12px;
  height: 36px;
  padding: 0 12px;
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
