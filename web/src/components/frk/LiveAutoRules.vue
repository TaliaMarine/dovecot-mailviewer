<script setup lang="ts">
// Rules (docs/spec/06 §3): when new mail matches a search, add a tag or put it in a case. A rule starts with the next message that
// arrives. What it would do to the mail that is here already is shown first, with the same preview and undo as any bulk action.
import { computed, ref, useId } from 'vue'
import type { useAutoRules, AutoRule } from '@/composables/useAutoRules'
import type { Case } from '@/composables/useCases'
import type { Tag } from '@/composables/useTags'

const props = defineProps<{ rules: ReturnType<typeof useAutoRules>; tags: readonly Tag[]; cases: readonly Case[] }>()
const emit = defineEmits<{ changed: [] }>()

const dialog = ref<HTMLDialogElement>()
const titleId = useId()
const name = ref('')
const query = ref('')
const tag = ref('')
const caseName = ref('')
const previewing = ref<number | null>(null)
const confirmDelete = ref<number | null>(null)
const fmt = (n: number) => n.toLocaleString('en')

const canMake = computed(() => name.value.trim() && query.value.trim() && (tag.value || caseName.value) && !props.rules.busy.value)

async function show(prefillQuery = '') {
  query.value = prefillQuery
  name.value = ''
  tag.value = props.tags[0]?.name ?? ''
  caseName.value = ''
  previewing.value = null
  confirmDelete.value = null
  props.rules.discard()
  dialog.value?.showModal()
  await props.rules.load()
}

async function make() {
  const actions = []
  if (tag.value) actions.push({ kind: 'tag' as const, name: tag.value })
  if (caseName.value) actions.push({ kind: 'case' as const, name: caseName.value })
  const made = await props.rules.create(name.value.trim(), query.value.trim(), actions)
  if (made) {
    name.value = ''
    query.value = ''
    emit('changed')
  }
}

async function toggle(r: AutoRule) {
  if (await props.rules.update(r.id, { enabled: !r.enabled })) emit('changed')
}

async function remove(r: AutoRule) {
  confirmDelete.value = null
  if (await props.rules.remove(r.id)) emit('changed')
}

async function preview(r: AutoRule) {
  previewing.value = r.id
  await props.rules.stageBackfill(r.id)
}

async function applyBatch(id: number) {
  if (await props.rules.applyBatch(id)) emit('changed')
}
async function undoBatch(id: number) {
  if (await props.rules.undoBatch(id)) emit('changed')
}

const actionText = (r: AutoRule) => r.actions.map((a) => (a.kind === 'tag' ? `tag “${a.name}”` : `case “${a.name}”`)).join(', ') || 'nothing (its tag or case was deleted)'
const batchText = (b: { kind: string; tag?: string; case?: string }) => (b.kind.startsWith('tag') ? `Tag “${b.tag}”` : `Case “${b.case}”`)

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="dlg" :aria-labelledby="titleId" aria-modal="true" @close="rules.discard()">
    <header>
      <h2 :id="titleId">Rules</h2>
      <span class="spacer" />
      <button type="button" class="btn" @click="dialog?.close()">Close</button>
    </header>
    <p class="hint">A rule looks at each new message once its text has been read. It never touches your mail server. Mail that is here already is left alone until you choose to apply the rule to it.</p>
    <p v-if="rules.error.value" class="problem" role="alert">{{ rules.error.value.detail || 'That did not work.' }}</p>

    <ul v-if="rules.rules.value.length" class="list" aria-label="Your rules">
      <li v-for="r in rules.rules.value" :key="r.id">
        <div class="top">
          <strong>{{ r.name }}</strong>
          <label class="on"><input type="checkbox" :checked="r.enabled" :disabled="rules.busy.value" @change="toggle(r)" /> On</label>
        </div>
        <p class="q">When new mail matches <code>{{ r.query }}</code>: {{ actionText(r) }}.</p>
        <p class="meta">{{ r.matched_total ? `Acted on ${fmt(r.matched_total)} ${r.matched_total === 1 ? 'message' : 'messages'} so far.` : 'Has not acted on a message yet.' }}</p>
        <div class="row">
          <button type="button" class="btn small" :disabled="rules.busy.value || !r.actions.length" @click="preview(r)">Apply to mail that is here…</button>
          <button v-if="confirmDelete !== r.id" type="button" class="btn small" @click="confirmDelete = r.id">Delete…</button>
          <template v-else>
            <span class="warn">What it tagged stays tagged.</span>
            <button type="button" class="btn small danger" @click="remove(r)">Delete the rule</button>
            <button type="button" class="btn small" @click="confirmDelete = null">Keep it</button>
          </template>
        </div>
        <div v-if="previewing === r.id" class="preview" role="status" aria-live="polite">
          <p v-if="!rules.backfill.value.length && rules.busy.value">Counting…</p>
          <ul v-else class="batches">
            <li v-for="b in rules.backfill.value" :key="b.id">
              <span>
                {{ batchText(b) }}: <strong>{{ fmt(b.state === 'staged' ? b.would_change : b.changed) }}</strong> of {{ fmt(b.matched) }} messages
                {{ b.state === 'staged' ? 'would change' : b.state === 'applied' ? 'changed' : 'changed, then undone' }}.
              </span>
              <button v-if="b.state === 'staged'" type="button" class="btn small primary" :disabled="rules.busy.value || b.would_change === 0" @click="applyBatch(b.id)">Apply</button>
              <button v-else-if="b.state === 'applied'" type="button" class="btn small" :disabled="rules.busy.value" @click="undoBatch(b.id)">Undo</button>
            </li>
          </ul>
        </div>
      </li>
    </ul>
    <p v-else class="empty">You have no rules yet.</p>

    <form class="make" @submit.prevent="make">
      <h3>New rule</h3>
      <label class="field"><span>Name</span><input v-model="name" type="text" maxlength="80" autocomplete="off" required /></label>
      <label class="field"><span>When new mail matches this search</span><input v-model="query" type="text" maxlength="500" autocomplete="off" spellcheck="false" placeholder="from:acme.test has:pdf" required /></label>
      <div class="two">
        <label class="field">
          <span>Add the tag</span>
          <select v-model="tag"><option value="">None</option><option v-for="t in tags" :key="t.id" :value="t.name">{{ t.name }}</option></select>
        </label>
        <label class="field">
          <span>Put it in the case</span>
          <select v-model="caseName"><option value="">None</option><option v-for="c in cases" :key="c.id" :value="c.name">{{ c.name }}</option></select>
        </label>
      </div>
      <div class="actions"><button type="submit" class="btn primary" :disabled="!canMake">Make the rule</button></div>
    </form>
  </dialog>
</template>

<style scoped>
.dlg {
  width: min(680px, calc(100vw - 32px));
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
}
h2 {
  margin: 0;
  font-size: 18px;
}
h3 {
  margin: 0 0 8px;
  font-size: 15px;
}
.spacer {
  flex: 1;
}
.hint,
.meta,
.q {
  margin: 6px 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.q {
  color: var(--frk-ink);
  font-size: 14px;
}
code {
  font-family: var(--frk-font-mono, monospace);
  font-size: 13px;
}
.list {
  list-style: none;
  margin: 10px 0;
  padding: 0;
  max-height: 34dvh;
  overflow: auto;
}
.list > li {
  padding: 10px 0;
  border-top: 1px solid var(--frk-hairline);
}
.top {
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.on {
  font-size: 13px;
}
.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 6px;
}
.warn {
  font-size: 13px;
  color: var(--frk-franked);
}
.preview {
  margin-top: 8px;
  padding: 8px 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: color-mix(in srgb, var(--frk-ink) 3%, var(--frk-paper));
  font-size: 14px;
}
.batches {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 6px;
}
.batches li {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 10px;
}
.make {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--frk-hairline);
}
.field {
  display: grid;
  gap: 4px;
  margin-bottom: 8px;
  font-size: 14px;
}
.field input,
.field select {
  min-height: 34px;
  padding: 0 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
}
.field input:focus-visible,
.field select:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.two {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
.actions {
  display: flex;
  justify-content: flex-end;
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
.btn:hover:not(:disabled) {
  background: var(--frk-hover);
}
.btn:disabled {
  opacity: 0.5;
  cursor: default;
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
@media (max-width: 560px) {
  .two {
    grid-template-columns: 1fr;
  }
}
</style>
