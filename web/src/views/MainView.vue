<script setup lang="ts">
// The main "sorting frame" screen (12 §3.1), running on mock data. Prototype for G-36.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useDisplay } from 'vuetify'
import { useBoxSize } from '@/composables/useBoxSize'
import {
  mdiMenu, mdiThemeLightDark, mdiWhiteBalanceSunny, mdiWeatherNight, mdiKeyboardOutline,
  mdiViewSplitVertical, mdiViewSplitHorizontal, mdiFormatListBulleted, mdiFormatAlignJustify, mdiFormatListText, mdiEmailSearchOutline,
} from '@mdi/js'
import FrkQueryBar from '@/components/frk/FrkQueryBar.vue'
import FrkSidebar from '@/components/frk/FrkSidebar.vue'
import FrkMessageList from '@/components/frk/FrkMessageList.vue'
import type { ListHandle } from '@/components/frk/listrow'
import FrkScrubber from '@/components/frk/FrkScrubber.vue'
import FrkReader from '@/components/frk/FrkReader.vue'
import FrkResizer from '@/components/frk/FrkResizer.vue'
import FrkUserMenu from '@/components/frk/FrkUserMenu.vue'
import { useMailStore, type Layout } from '@/stores/mail'
import { runQuery, chipText } from '@/prototype/data'
import { useThemeMode } from '@/theme/useThemeMode'

const store = useMailStore()
const { mode, name: themeName, cycle } = useThemeMode()
const { smAndDown } = useDisplay()

const queryBar = ref<InstanceType<typeof FrkQueryBar>>()
const list = ref<ListHandle>()
const mainEl = ref<HTMLElement>()
const { width: mainW, height: mainH } = useBoxSize(mainEl)

const topIndex = ref(0)
const readerOpen = ref(false) // full-screen reader (list-only layout and phones)
const readerCollapsed = ref(false)
const sheet = ref(false)
const sidebarOverlay = ref(false)

const START = Date.UTC(2012, 2, 1)
const queryKey = computed(() => store.chips.map(chipText).join(' ') + '|' + store.text)
const items = computed(() => store.results)
const stacked = computed(() => smAndDown.value || store.layout === 'list')
const showInlineReader = computed(() => !stacked.value && !readerCollapsed.value)
const showOverlayReader = computed(() => stacked.value && readerOpen.value && store.selected != null)
const showSidebar = computed(() => !smAndDown.value && store.sidebarOpen)

const listMax = computed(() => Math.max(420, mainW.value - 480 - 15))
const listMaxH = computed(() => Math.max(200, mainH.value - 240))

function select(i: number, open = false) {
  const m = items.value[i]
  if (!m) return
  store.selectedId = m.id
  if (open || smAndDown.value) readerOpen.value = true
}
const selIndex = computed(() => items.value.findIndex((m) => m.id === store.selectedId))

// A message becomes "read" (in this app only, G-03a) after it has stayed selected for a moment.
let readTimer: ReturnType<typeof setTimeout> | undefined
watch(
  () => [store.selectedId, showInlineReader.value || showOverlayReader.value] as const,
  ([id, visible]) => {
    clearTimeout(readTimer)
    if (id == null || !visible) return
    readTimer = setTimeout(() => store.selected && store.markRead(store.selected), 700)
  },
)
onBeforeUnmount(() => clearTimeout(readTimer))

watch(items, (list) => {
  if (store.selectedId != null && !list.some((m) => m.id === store.selectedId)) {
    store.selectedId = null
    readerOpen.value = false
  }
})

function inField(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null
  return !!t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA' || t.isContentEditable || t.getAttribute('role') === 'slider' || t.getAttribute('role') === 'separator')
}

function onKey(e: KeyboardEvent) {
  if (e.metaKey || e.ctrlKey || e.altKey || inField(e) || sheet.value) return
  switch (e.key) {
    case 'j':
    case 'ArrowDown':
      select(Math.min(items.value.length - 1, selIndex.value + 1))
      break
    case 'k':
    case 'ArrowUp':
      select(Math.max(0, selIndex.value < 0 ? 0 : selIndex.value - 1))
      break
    case 'o':
    case 'Enter':
      if (store.selected) readerOpen.value = true
      else select(0, true)
      break
    case 'u':
    case 'Escape':
      if (readerOpen.value) readerOpen.value = false
      else if (sidebarOverlay.value) sidebarOverlay.value = false
      else store.selectedId = null
      break
    case '/':
      queryBar.value?.focus()
      break
    case '?':
      sheet.value = true
      break
    case 'm':
      if (store.selected) store.toggleRead(store.selected)
      break
    case '[':
      if (smAndDown.value) sidebarOverlay.value = !sidebarOverlay.value
      else store.sidebarOpen = !store.sidebarOpen
      break
    case ']':
      readerCollapsed.value = !readerCollapsed.value
      break
    default:
      return
  }
  e.preventDefault()
}
onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

// "Remove 'date:2025' to see 37 results": the relaxed query that recovers the most mail (12 §8).
const relaxation = computed(() => {
  if (items.value.length > 0 || !store.hasQuery) return null
  let best: { label: string; count: number; apply: () => void } | null = null
  for (const [i, c] of store.chips.entries()) {
    const rest = store.chips.filter((_, j) => j !== i)
    const count = runQuery(store.all, rest, store.text, store.isRead).length
    if (count > (best?.count ?? 0)) best = { label: chipText(c), count, apply: () => store.setChips(rest, store.text) }
  }
  return best
})

const layouts: { key: Layout; label: string; icon: string }[] = [
  { key: 'side', label: 'Preview on the side', icon: mdiViewSplitVertical },
  { key: 'bottom', label: 'Preview below', icon: mdiViewSplitHorizontal },
  { key: 'list', label: 'List only', icon: mdiFormatListBulleted },
]
const themeIcon = computed(() => (mode.value === 'system' ? mdiThemeLightDark : mode.value === 'light' ? mdiWhiteBalanceSunny : mdiWeatherNight))

const SHORTCUTS: [string, string][] = [
  ['j / k', 'Next / previous message'],
  ['o, Enter', 'Open the message full screen'],
  ['u, Esc', 'Back to the list'],
  ['/', 'Focus the search bar'],
  ['m', 'Mark read or unread. Only in this app, never on the server'],
  ['[', 'Show or hide the sidebar'],
  [']', 'Show or hide the reader'],
  ['?', 'This sheet'],
  ['Alt + ← →', 'Resize the focused divider'],
  ['↑ ↓  PgUp PgDn  Enter', 'On the timeline: move a month, a year, jump'],
]
</script>

<template>
  <div class="frame">
    <header class="top">
      <button type="button" class="tool" :aria-label="smAndDown ? 'Open navigation' : store.sidebarOpen ? 'Hide sidebar ([)' : 'Show sidebar ([)'" @click="smAndDown ? (sidebarOverlay = !sidebarOverlay) : (store.sidebarOpen = !store.sidebarOpen)">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMenu" /></svg>
      </button>
      <span class="brand">Franking</span>
      <FrkQueryBar ref="queryBar" class="qb" />
      <div class="tools">
        <button type="button" class="tool" aria-label="Keyboard shortcuts (?)" title="Keyboard shortcuts (?)" @click="sheet = true">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiKeyboardOutline" /></svg>
        </button>
        <button type="button" class="tool" :aria-label="`Theme: ${mode}. Press to change.`" :title="`Theme: ${mode}`" @click="cycle">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="themeIcon" /></svg>
        </button>
        <FrkUserMenu />
      </div>
    </header>
    <!-- Until a mailbox can be connected (02 §3) the list is generated, and must not pass for the user's own mail. -->
    <p class="sample" role="status">
      <strong>Sample data.</strong> These messages are generated for this preview. Your own mailbox appears here once it is connected.
    </p>

    <div class="body">
      <aside v-if="showSidebar" class="sidebar" :style="{ width: `${store.sidebarWidth}px` }">
        <FrkSidebar />
      </aside>
      <FrkResizer v-if="showSidebar" v-model="store.sidebarWidth" orientation="vertical" :min="200" :max="360" label="Resize sidebar" />

      <template v-if="smAndDown && sidebarOverlay">
        <div class="scrim" @click="sidebarOverlay = false" />
        <aside class="sidebar overlay"><FrkSidebar @navigate="sidebarOverlay = false" /></aside>
      </template>

      <main ref="mainEl" class="main" :class="[store.layout, { stacked }]">
        <section
          class="listpane"
          aria-label="Results"
          :style="showInlineReader ? (store.layout === 'bottom' ? { height: `${store.listHeight}px`, flex: 'none' } : { width: `${Math.min(store.listWidth, listMax)}px`, flex: 'none' }) : { flex: 1 }"
        >
          <div class="listhead">
            <span class="count tnum" aria-live="polite">{{ items.length.toLocaleString('en') }} {{ items.length === 1 ? 'result' : 'results' }}</span>
            <span class="spacer" />
            <div class="seg" role="group" aria-label="Row density">
              <button type="button" :aria-pressed="store.density === 'comfortable'" title="Comfortable rows" @click="store.density = 'comfortable'">
                <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFormatListText" /></svg><span class="sr-only">Comfortable rows</span>
              </button>
              <button type="button" :aria-pressed="store.density === 'compact'" title="Compact rows" @click="store.density = 'compact'">
                <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiFormatAlignJustify" /></svg><span class="sr-only">Compact rows</span>
              </button>
            </div>
            <div v-if="!smAndDown" class="seg" role="group" aria-label="Layout">
              <button v-for="l in layouts" :key="l.key" type="button" :aria-pressed="store.layout === l.key" :title="l.label" @click="store.layout = l.key">
                <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="l.icon" /></svg><span class="sr-only">{{ l.label }}</span>
              </button>
            </div>
          </div>

          <div class="listbody">
            <div v-if="items.length === 0" class="empty">
              <div class="envelope" aria-hidden="true" />
              <svg class="big" viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiEmailSearchOutline" /></svg>
              <p class="lead">No messages match all of these filters.</p>
              <p v-if="relaxation">
                <button type="button" class="link" @click="relaxation.apply()">Remove “{{ relaxation.label }}”</button>
                to see {{ relaxation.count.toLocaleString('en') }} {{ relaxation.count === 1 ? 'result' : 'results' }}.
              </p>
              <p v-else><button type="button" class="link" @click="store.clearQuery()">Clear the search</button></p>
            </div>
            <template v-else>
              <FrkMessageList
                ref="list"
                :items="items"
                :selected-id="store.selectedId"
                :density="store.density"
                :is-read="store.isRead"
                :reset-key="queryKey"
                @select="(m) => select(items.indexOf(m))"
                @open="(m) => select(items.indexOf(m), true)"
                @top="(i) => (topIndex = i)"
              />
              <FrkScrubber :items="items" :top-index="topIndex" :theme="themeName" :start="START" @jump="(i) => list?.scrollToIndex(i)" />
            </template>
          </div>
        </section>

        <FrkResizer v-if="showInlineReader && store.layout === 'side'" v-model="store.listWidth" orientation="vertical" :min="420" :max="listMax" label="Resize message list" />
        <FrkResizer v-if="showInlineReader && store.layout === 'bottom'" v-model="store.listHeight" orientation="horizontal" :min="140" :max="listMaxH" label="Resize message list" />

        <section v-if="showInlineReader" class="readerpane" aria-label="Reader">
          <FrkReader v-if="store.selected" :key="store.selected.id" :msg="store.selected" :show-back="false" />
          <div v-else class="empty">
            <div class="envelope" aria-hidden="true" />
            <p class="lead">Select a message to read it.</p>
            <p class="dim">j and k move, ? shows every shortcut.</p>
          </div>
        </section>

        <section v-if="showOverlayReader" class="readerpane overlay" aria-label="Reader">
          <FrkReader :key="store.selected!.id" :msg="store.selected!" :show-back="true" @back="readerOpen = false" />
        </section>
      </main>
    </div>

    <v-dialog v-model="sheet" max-width="520">
      <v-card title="Keyboard shortcuts" class="sheet">
        <v-card-text>
          <dl>
            <template v-for="[k, d] in SHORTCUTS" :key="k">
              <dt><kbd>{{ k }}</kbd></dt>
              <dd>{{ d }}</dd>
            </template>
          </dl>
        </v-card-text>
        <v-card-actions><v-spacer /><v-btn @click="sheet = false">Close</v-btn></v-card-actions>
      </v-card>
    </v-dialog>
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
.sample {
  flex: none;
  margin: 0;
  padding: 5px 12px;
  font-size: 13px;
  color: var(--frk-pending);
  border-bottom: 1px dashed var(--frk-pending);
}
.brand {
  font-weight: 700;
  font-size: 16px;
  letter-spacing: 0.01em;
}
.qb {
  flex: 1;
  max-width: 820px;
}
.tools {
  margin-left: auto;
  display: flex;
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
.tool:hover {
  background: var(--frk-hover);
}
.tool:focus-visible {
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
.main.bottom:not(.stacked) {
  flex-direction: column;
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
.count {
  font-size: 13px;
  font-weight: 600;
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
.seg button:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.seg svg {
  width: 18px;
  height: 18px;
}
.listbody {
  flex: 1;
  min-height: 0;
  display: flex;
}
.listbody > :first-child {
  flex: 1;
  min-width: 0;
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
.empty {
  position: relative;
  flex: 1;
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  padding: 24px;
  text-align: center;
  box-sizing: border-box;
}
/* The security-envelope pattern: used in empty states only (12 §1.2). */
.envelope {
  position: absolute;
  inset: 0;
  opacity: 0.55;
  background-image:
    repeating-linear-gradient(45deg, color-mix(in srgb, var(--frk-registered) 9%, transparent) 0 1px, transparent 1px 7px),
    repeating-linear-gradient(-45deg, color-mix(in srgb, var(--frk-registered) 9%, transparent) 0 1px, transparent 1px 7px);
  mask-image: radial-gradient(ellipse at center, transparent 18%, black 90%);
}
.empty > :not(.envelope) {
  position: relative;
  margin: 0;
}
.big {
  width: 40px;
  height: 40px;
  color: var(--frk-ink-muted);
}
.lead {
  font-size: 16px;
  font-weight: 600;
  text-wrap: balance;
}
.dim {
  color: var(--frk-ink-muted);
}
.link {
  all: unset;
  cursor: pointer;
  color: var(--frk-registered);
  text-decoration: underline;
}
.link:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
dl {
  display: grid;
  grid-template-columns: max-content 1fr;
  gap: 8px 16px;
  margin: 0;
}
dt {
  text-align: right;
}
dd {
  margin: 0;
}
kbd {
  font-family: var(--frk-mono);
  font-size: 12.5px;
  padding: 1px 6px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-mark);
  background: var(--frk-frame);
  white-space: nowrap;
}
@media (max-width: 839px) {
  .brand {
    display: none;
  }
}
</style>
