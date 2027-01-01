<script setup lang="ts">
// A case laid out in time (docs/spec/06 §4): its messages oldest first, the silences between them, a note on each, and whether it is
// open or closed. Mail the person ignored is left out and counted. A message that has left the server is shown as what the
// index remembers of it.
import { computed, nextTick, ref, useId } from 'vue'
import { caseQuery, type Case, type useCases } from '@/composables/useCases'

const props = defineProps<{ cases: ReturnType<typeof useCases> }>()
const emit = defineEmits<{ search: [query: string]; export: [query: string, count: number]; changed: [] }>()

const dialog = ref<HTMLDialogElement>()
const titleId = useId()
const current = ref<Case | null>(null)
const editing = ref<number | null>(null)
const draft = ref('')
const editor = ref<HTMLTextAreaElement[]>()
const confirmDelete = ref(false)
const fmt = (n: number) => n.toLocaleString('en')
const day = (iso: string) => new Date(iso).toLocaleDateString('en', { year: 'numeric', month: 'short', day: 'numeric' })

const tl = computed(() => props.cases.timeline.value)
/** The timeline as one list, the silences between the messages in their place. */
const rows = computed(() => {
  const t = tl.value
  if (!t) return []
  const out: ({ type: 'item'; item: (typeof t.items)[number] } | { type: 'gap'; gap: (typeof t.gaps)[number] })[] = []
  const gapAt = new Map(t.gaps.map((g) => [g.to, g]))
  for (const item of t.items) {
    const g = gapAt.get(item.received_at)
    if (g) out.push({ type: 'gap', gap: g })
    out.push({ type: 'item', item })
  }
  return out
})

async function show(c: Case) {
  current.value = c
  editing.value = null
  confirmDelete.value = false
  dialog.value?.showModal()
  await props.cases.loadTimeline(c.id)
}

async function beginNote(id: number, note: string) {
  editing.value = id
  draft.value = note
  await nextTick()
  editor.value?.[0]?.focus()
}
async function saveNote(id: number) {
  if (!current.value) return
  if (await props.cases.setNote(current.value.id, id, draft.value.trim())) editing.value = null
}

async function toggleStatus() {
  const c = tl.value?.case
  if (!c) return
  const made = await props.cases.update(c.id, { status: c.status === 'open' ? 'closed' : 'open' })
  if (made) {
    await props.cases.loadTimeline(c.id)
    emit('changed')
  }
}
async function removeCase() {
  const c = tl.value?.case
  if (!c) return
  if (await props.cases.remove(c.id)) {
    dialog.value?.close()
    emit('changed')
  }
}
function showInSearch() {
  const c = tl.value?.case
  if (!c) return
  dialog.value?.close()
  emit('search', caseQuery(c.name))
}
function exportCase() {
  const c = tl.value?.case
  if (!c) return
  dialog.value?.close()
  emit('export', caseQuery(c.name), c.count)
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="dlg" :aria-labelledby="titleId" aria-modal="true">
    <header>
      <h2 :id="titleId">{{ tl?.case.name ?? current?.name }}</h2>
      <span v-if="tl" class="status" :data-status="tl.case.status">{{ tl.case.status === 'open' ? 'Open' : 'Closed' }}</span>
      <span class="spacer" />
      <button type="button" class="btn" @click="dialog?.close()">Close</button>
    </header>
    <p v-if="cases.timelineLoading.value" role="status">Loading…</p>
    <p v-if="cases.error.value" class="problem" role="alert">{{ cases.error.value.detail || 'That did not work.' }}</p>

    <template v-if="tl">
      <p class="summary">
        {{ fmt(tl.case.count) }} {{ tl.case.count === 1 ? 'message' : 'messages' }}<template v-if="tl.case.first_at && tl.case.last_at">, from {{ day(tl.case.first_at) }} to {{ day(tl.case.last_at) }}</template>.
        <template v-if="tl.hidden"> {{ fmt(tl.hidden) }} {{ tl.hidden === 1 ? 'is' : 'are' }} ignored and not shown.</template>
        <template v-if="tl.truncated"> Only the oldest {{ fmt(tl.items.length) }} are shown.</template>
      </p>
      <p v-if="tl.case.description" class="desc">{{ tl.case.description }}</p>
      <div class="bar">
        <button type="button" class="btn" @click="showInSearch">Show in search</button>
        <button type="button" class="btn" @click="exportCase">Export this case…</button>
        <button type="button" class="btn" @click="toggleStatus">{{ tl.case.status === 'open' ? 'Close the case' : 'Reopen the case' }}</button>
        <button v-if="!confirmDelete" type="button" class="btn" @click="confirmDelete = true">Delete…</button>
        <template v-else>
          <span class="warn">Deleting removes the case and its notes. The messages stay.</span>
          <button type="button" class="btn danger" @click="removeCase">Delete the case</button>
          <button type="button" class="btn" @click="confirmDelete = false">Keep it</button>
        </template>
      </div>

      <p v-if="!tl.items.length" class="empty">Nothing in this case yet. Select messages and choose “Add to a case…”.</p>
      <ol v-else class="line" aria-label="Messages in date order">
        <template v-for="r in rows" :key="r.type === 'item' ? `i${r.item.id}` : `g${r.gap.to}`">
          <li v-if="r.type === 'gap'" class="gap" role="note">No messages for {{ fmt(r.gap.days) }} days ({{ day(r.gap.from) }} to {{ day(r.gap.to) }})</li>
          <li v-else class="item" :class="{ gone: r.item.removed }">
            <span class="when tnum">{{ day(r.item.received_at) }}</span>
            <div class="what">
              <p class="subj">{{ r.item.subject || '(no subject)' }}<span v-if="r.item.removed" class="badge">no longer on the server</span></p>
              <p class="from">{{ r.item.from.name || r.item.from.address }}<template v-if="r.item.mailbox"> · {{ r.item.mailbox }}</template><template v-if="r.item.source !== 'user'"> · added by {{ r.item.source }}</template></p>
              <template v-if="editing === r.item.id">
                <label class="sr-only" :for="`note-${r.item.id}`">Note on this message</label>
                <textarea :id="`note-${r.item.id}`" ref="editor" v-model="draft" rows="3" maxlength="5000" @keydown.ctrl.enter.prevent="saveNote(r.item.id)" @keydown.meta.enter.prevent="saveNote(r.item.id)" />
                <div class="row">
                  <button type="button" class="btn small primary" @click="saveNote(r.item.id)">Save the note</button>
                  <button type="button" class="btn small" @click="editing = null">Cancel</button>
                </div>
              </template>
              <template v-else>
                <p v-if="r.item.note" class="note">{{ r.item.note }}</p>
                <button type="button" class="link" @click="beginNote(r.item.id, r.item.note ?? '')">{{ r.item.note ? 'Edit the note' : 'Add a note' }}</button>
              </template>
            </div>
          </li>
        </template>
      </ol>
    </template>
  </dialog>
</template>

<style scoped>
.dlg {
  width: min(760px, calc(100vw - 32px));
  max-height: calc(100dvh - 48px);
  padding: 18px 22px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
}
.dlg::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
header {
  display: flex;
  align-items: center;
  gap: 10px;
}
h2 {
  margin: 0;
  font-size: 18px;
}
.spacer {
  flex: 1;
}
.status {
  padding: 1px 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: 10px;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.status[data-status='open'] {
  color: var(--frk-registered);
  border-color: var(--frk-registered);
}
.summary,
.desc {
  margin: 8px 0;
  font-size: 14px;
}
.desc {
  color: var(--frk-ink-muted);
  white-space: pre-wrap;
}
.bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 10px 0 14px;
}
.warn {
  font-size: 13px;
  color: var(--frk-franked);
}
.line {
  margin: 0;
  padding: 0;
  list-style: none;
  max-height: 52dvh;
  overflow: auto;
}
.item {
  display: grid;
  grid-template-columns: 96px 1fr;
  gap: 12px;
  padding: 8px 0;
  border-top: 1px solid var(--frk-hairline);
}
.when {
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.subj {
  margin: 0;
  font-weight: 600;
}
.from {
  margin: 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.gone .subj {
  color: var(--frk-ink-muted);
}
.badge {
  margin-left: 8px;
  padding: 0 6px;
  border: 1px solid var(--frk-hairline);
  border-radius: 8px;
  font-size: 11px;
  font-weight: 400;
  color: var(--frk-ink-muted);
}
.note {
  margin: 4px 0;
  padding: 6px 8px;
  border-left: 3px solid var(--frk-registered);
  background: color-mix(in srgb, var(--frk-ink) 3%, var(--frk-paper));
  font-size: 14px;
  white-space: pre-wrap;
}
.gap {
  padding: 6px 0;
  border-top: 1px dashed var(--frk-hairline);
  font-size: 13px;
  font-style: italic;
  color: var(--frk-ink-muted);
  text-align: center;
}
textarea {
  box-sizing: border-box;
  width: 100%;
  margin-top: 4px;
  padding: 6px 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
}
textarea:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.row {
  display: flex;
  gap: 8px;
  margin-top: 6px;
}
.link {
  all: unset;
  cursor: pointer;
  font-size: 13px;
  color: var(--frk-registered);
  text-decoration: underline;
}
.link:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.empty {
  color: var(--frk-ink-muted);
}
.problem {
  padding: 8px 10px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
  font-size: 14px;
}
.btn {
  min-height: 34px;
  padding: 0 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  cursor: pointer;
}
.btn.small {
  min-height: 28px;
  font-size: 13px;
}
.btn:hover {
  background: var(--frk-hover);
}
.btn.primary {
  border-color: var(--frk-registered);
  background: var(--frk-registered);
  color: var(--frk-on-accent);
}
.btn.danger {
  border-color: var(--frk-franked);
  color: var(--frk-franked);
}
.btn:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}
</style>
