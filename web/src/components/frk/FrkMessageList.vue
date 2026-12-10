<script setup lang="ts" generic="T extends ListRow">
// Custom virtual list with fixed row heights per density (12 §4). Only the visible window is in the DOM.
import { computed, nextTick, onMounted, ref, shallowRef, watch } from 'vue'
import { useBoxSize } from '@/composables/useBoxSize'
import { mdiNoteTextOutline, mdiPaperclip } from '@mdi/js'
import { NOW } from '@/prototype/data'
import type { Density } from '@/stores/mail'
import MarkedText from './MarkedText.vue'
import type { ListRow } from './listrow'

const props = defineProps<{
  items: readonly T[]
  selectedId: number | string | null
  density: Density
  isRead: (m: T) => boolean
  /** Changes when the rows are a different set rather than more of the same one. The list scrolls to the top then. */
  resetKey?: string | number
  /** "Today", for the date column. The prototype's sample data lives in a fixed year; real mail uses Date.now(). */
  now?: number
}>()
const emit = defineEmits<{ select: [m: T]; open: [m: T]; top: [index: number]; end: [] }>()

const hasAtt = (m: T) => (m.hasAttachments ?? (m.attachments ? m.attachments.length > 0 : false)) as boolean

const ROW = computed(() => (props.density === 'comfortable' ? 40 : 28))
const OVERSCAN = 6

const scroller = ref<HTMLElement>()
const scrollTop = ref(0)
const { height: viewH } = useBoxSize(scroller, { width: 0, height: 600 })

const first = computed(() => Math.max(0, Math.floor(scrollTop.value / ROW.value) - OVERSCAN))
const last = computed(() => Math.min(props.items.length, Math.ceil((scrollTop.value + viewH.value) / ROW.value) + OVERSCAN))
const windowed = shallowRef<T[]>([])
watch([first, last, () => props.items], () => (windowed.value = props.items.slice(first.value, last.value)), { immediate: true })

// Near the end of what is loaded: the owner of the list may fetch the next page. It is told again whenever the
// window moves or more rows arrive, so it must ignore calls while it is already loading.
watch([last, () => props.items.length], ([l, n]) => {
  if (n > 0 && l >= n - 15) emit('end')
})

const topIndex = computed(() => Math.min(props.items.length - 1, Math.max(0, Math.floor(scrollTop.value / ROW.value))))
watch(topIndex, (i) => emit('top', i), { immediate: true })

function onScroll() {
  scrollTop.value = scroller.value?.scrollTop ?? 0
}

function scrollToIndex(i: number, align: 'start' | 'nearest' = 'start') {
  const el = scroller.value
  if (!el) return
  const y = i * ROW.value
  if (align === 'start') el.scrollTop = y
  else if (y < el.scrollTop) el.scrollTop = y
  else if (y + ROW.value > el.scrollTop + el.clientHeight) el.scrollTop = y + ROW.value - el.clientHeight
  onScroll()
}
defineExpose({ scrollToIndex, focus: () => scroller.value?.focus() })

// A different result set (another folder, another query): back to the top. The owner says so with resetKey. Appending the
// next page of the same set must NOT move the list, so this cannot watch the items themselves.
watch(
  () => props.resetKey,
  async () => {
    await nextTick()
    if (scroller.value) scroller.value.scrollTop = 0
    onScroll()
  },
)
// Keep the selection in view when it changes from the keyboard.
watch(
  () => props.selectedId,
  (id) => {
    if (id == null) return
    const i = props.items.findIndex((m) => m.id === id)
    if (i >= 0) scrollToIndex(i, 'nearest')
  },
)
onMounted(onScroll)

const dayFmt = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short' })
const dayYearFmt = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })
const timeFmt = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit' })
const longFmt = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'long' })

function when(ms: number): string {
  const today = new Date(props.now ?? NOW)
  const d = new Date(ms)
  if (d.toDateString() === today.toDateString()) return timeFmt.format(d)
  return d.getFullYear() === today.getFullYear() ? dayFmt.format(d) : dayYearFmt.format(d)
}
function label(m: T): string {
  const parts = [props.isRead(m) ? '' : 'unread', `from ${m.fromName}`, m.subject, longFmt.format(new Date(m.date))]
  if (hasAtt(m)) parts.push('has attachment')
  if (m.groupCount) parts.push(`${m.groupCount} matching messages`)
  return parts.filter(Boolean).join(', ')
}
</script>

<template>
  <div
    ref="scroller"
    class="list"
    :class="density"
    role="listbox"
    tabindex="0"
    aria-label="Messages"
    @scroll.passive="onScroll"
  >
    <div class="spacer" :style="{ height: `${items.length * ROW}px` }">
      <div
        v-for="(m, k) in windowed"
        :key="m.id"
        class="row"
        :class="{ unread: !isRead(m), sel: m.id === selectedId }"
        role="option"
        :aria-selected="m.id === selectedId"
        :aria-posinset="first + k + 1"
        :aria-setsize="items.length"
        :aria-label="label(m)"
        :style="{ transform: `translateY(${(first + k) * ROW}px)`, height: `${ROW}px` }"
        @click="emit('select', m)"
        @dblclick="emit('open', m)"
      >
        <span class="mark" aria-hidden="true" />
        <template v-if="density === 'comfortable'">
          <div class="two">
            <div class="l1">
              <span class="from">{{ m.fromName }}</span>
              <span class="subj"><MarkedText :text="m.subject" :parts="m.subjectParts" /></span>
            </div>
            <div class="l2">
              <span class="snip"><MarkedText :text="m.snippet" :parts="m.snippetParts" /></span>
              <span v-if="m.hasNote" class="note" title="You wrote a note on this message"><svg viewBox="0 0 24 24" role="img" aria-label="Has a note"><path :d="mdiNoteTextOutline" /></svg></span>
              <span v-if="m.tags?.length" class="tags"><span v-for="t in m.tags" :key="t" class="tag">{{ t }}</span></span>
            </div>
          </div>
        </template>
        <template v-else>
          <span class="from">{{ m.fromName }}</span>
          <span class="subj"><MarkedText :text="m.subject" :parts="m.subjectParts" /><span class="snip"> — <MarkedText :text="m.snippet" :parts="m.snippetParts" /></span></span>
        </template>
        <span v-if="m.groupCount" class="grp tnum" :title="`${m.groupCount} matching messages`" aria-hidden="true">{{ m.groupCount }}</span>
        <svg v-if="hasAtt(m)" class="att" viewBox="0 0 24 24" role="img" aria-label="Has attachment"><path :d="mdiPaperclip" /></svg>
        <time class="when tnum" :datetime="new Date(m.date).toISOString()">{{ when(m.date) }}</time>
      </div>
    </div>
  </div>
</template>

<style scoped>
.list {
  position: relative;
  height: 100%;
  overflow-y: auto;
  overflow-x: hidden;
  contain: strict;
  outline-offset: -2px;
}
.spacer {
  position: relative;
}
.row {
  position: absolute;
  inset: 0 0 auto 0;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 12px 0 10px;
  box-sizing: border-box;
  border-bottom: 1px solid var(--frk-hairline);
  cursor: default;
  will-change: transform;
}
.row:hover {
  background: var(--frk-hover);
}
.row.sel {
  background: var(--frk-select);
  box-shadow: inset 2px 0 0 var(--frk-registered);
}
/* Unread is weight plus a dot, never colour alone (12 §10). */
.mark {
  flex: none;
  width: 8px;
  height: 8px;
  border-radius: 50%;
}
.unread .mark {
  background: var(--frk-franked);
}
.unread .from,
.unread .subj {
  font-weight: 700;
}
.two {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  justify-content: center;
}
.l1,
.l2 {
  display: flex;
  gap: 10px;
  min-width: 0;
  white-space: nowrap;
}
.l1 {
  font-size: 14px;
  line-height: 19px;
}
.l2 {
  font-size: 12px;
  line-height: 15px;
  color: var(--frk-ink-muted);
}
.from {
  flex: none;
  width: 168px;
  overflow: hidden;
  text-overflow: ellipsis;
}
.subj {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}
.snip,
.l2 .snip {
  color: var(--frk-ink-muted);
  font-weight: 400;
  overflow: hidden;
  text-overflow: ellipsis;
}
.compact .row {
  font-size: 13px;
}
.compact .from {
  width: 150px;
}
.note {
  flex: none;
  margin-left: 8px;
  color: var(--frk-pending);
}
.note svg {
  width: 14px;
  height: 14px;
  fill: currentColor;
  vertical-align: -2px;
}
.tags {
  display: inline-flex;
  gap: 4px;
  margin-left: 8px;
  flex: none;
}
.tag {
  padding: 0 7px;
  border: 1px solid var(--frk-hairline);
  border-radius: 10px;
  font-size: 11px;
  line-height: 16px;
  color: var(--frk-ink-muted);
  white-space: nowrap;
}
.grp {
  flex: none;
  min-width: 22px;
  padding: 0 6px;
  border-radius: 10px;
  background: var(--frk-select);
  color: var(--frk-registered);
  font-size: 12px;
  line-height: 20px;
  text-align: center;
}
.att {
  flex: none;
  width: 16px;
  height: 16px;
  fill: var(--frk-ink-muted);
}
.when {
  flex: none;
  min-width: 64px;
  text-align: right;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.unread .when {
  color: var(--frk-ink);
}
@media (max-width: 839px) {
  .from {
    width: 110px;
  }
}
</style>
