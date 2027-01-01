<script setup lang="ts">
// Putting a selection in a case, or taking it out (docs/spec/06 §4): the same preview and undo as tagging. A case is a collection for
// one matter; it stays in this app and nothing is written to the mail server.
import { computed, nextTick, ref, useId, watch } from 'vue'
import { CONFIRM_OVER, type Selection } from '@/composables/useTags'
import type { CaseBatch, CaseKind, useCases } from '@/composables/useCases'

const props = defineProps<{ cases: ReturnType<typeof useCases> }>()
const emit = defineEmits<{ applied: [batch: CaseBatch] }>()

const NEW = '__new__'
const dialog = ref<HTMLDialogElement>()
const nameInput = ref<HTMLInputElement>()
const titleId = useId()
const label = ref('')
const selection = ref<Selection>({})
const kind = ref<CaseKind>('case.add')
const chosen = ref<string>(NEW)
const newName = ref('')
const busy = ref(false)
const fmt = (n: number) => n.toLocaleString('en')

const staged = computed(() => props.cases.staged.value)
const existing = computed(() => props.cases.cases.value)
const big = computed(() => (staged.value?.matched ?? 0) > CONFIRM_OVER)
const unchangedNote = computed(() => {
  const b = staged.value
  if (!b || b.would_change >= b.matched) return ''
  return ` (${fmt(b.matched - b.would_change)} ${kind.value === 'case.add' ? 'are in it already' : 'are not in it'})`
})

async function show(target: { label: string; selection: Selection }) {
  label.value = target.label
  selection.value = target.selection
  kind.value = 'case.add'
  newName.value = ''
  props.cases.discard()
  dialog.value?.showModal()
  await props.cases.load()
  chosen.value = existing.value.find((c) => c.status === 'open')?.name ?? NEW
  await nextTick()
  if (chosen.value === NEW) nameInput.value?.focus()
}

watch([kind, chosen], () => {
  if (!dialog.value?.open) return
  if (chosen.value === NEW) return props.cases.discard()
  void props.cases.stage(selection.value, kind.value, chosen.value)
})

async function makeAndPreview() {
  busy.value = true
  const made = await props.cases.create(newName.value.trim())
  busy.value = false
  if (made) {
    chosen.value = made.name
    kind.value = 'case.add'
    void props.cases.stage(selection.value, 'case.add', made.name)
  }
}

async function apply() {
  if (!staged.value) return
  busy.value = true
  const done = await props.cases.apply(staged.value.id)
  busy.value = false
  if (done) {
    props.cases.discard()
    dialog.value?.close()
    emit('applied', done)
  }
}

function close() {
  props.cases.discard()
  dialog.value?.close()
}

const verb = computed(() => (kind.value === 'case.add' ? 'Add to the case' : 'Take out of the case'))
const applyLabel = computed(() => (big.value ? `${verb.value}: ${fmt(staged.value?.matched ?? 0)} messages` : verb.value))

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="dlg" :aria-labelledby="titleId" aria-modal="true" @close="props.cases.discard()">
    <form @submit.prevent="chosen === NEW ? makeAndPreview() : apply()">
      <h2 :id="titleId">Case for {{ label }}</h2>

      <fieldset class="mode">
        <legend class="sr-only">What to do</legend>
        <label><input v-model="kind" type="radio" value="case.add" /> Put in a case</label>
        <label><input v-model="kind" type="radio" value="case.remove" :disabled="!existing.length" /> Take out of a case</label>
      </fieldset>

      <label class="field">
        <span>Case</span>
        <select v-model="chosen">
          <option v-for="c in existing" :key="c.id" :value="c.name">{{ c.name }} ({{ fmt(c.count) }}){{ c.status === 'closed' ? ' · closed' : '' }}</option>
          <option v-if="kind === 'case.add'" :value="NEW">New case…</option>
        </select>
      </label>
      <label v-if="chosen === NEW && kind === 'case.add'" class="field">
        <span>Name of the new case</span>
        <input ref="nameInput" v-model="newName" type="text" maxlength="80" autocomplete="off" required />
      </label>

      <div class="preview" role="status" aria-live="polite">
        <template v-if="cases.staging.value">Counting…</template>
        <template v-else-if="staged">
          <p class="lead"><strong>{{ fmt(staged.would_change) }}</strong> of {{ fmt(staged.matched) }} messages would change{{ unchangedNote }}.</p>
          <ul v-if="staged.samples.length" class="samples" aria-label="Examples">
            <li v-for="s in staged.samples" :key="s.id"><span class="subj">{{ s.subject || '(no subject)' }}</span> <span class="from">{{ s.from.name || s.from.address }}</span></li>
          </ul>
        </template>
        <template v-else-if="chosen === NEW">Name the case to see what it would do.</template>
      </div>
      <p class="hint">Cases stay in this app. Nothing is written to your mail server, and you can undo this for 24 hours.</p>
      <p v-if="cases.error.value" class="problem" role="alert">{{ cases.error.value.detail || 'That did not work.' }}</p>

      <div class="actions">
        <button type="button" class="btn" @click="close">Cancel</button>
        <button v-if="chosen === NEW" type="submit" class="btn primary" :disabled="busy || !newName.trim()">Make the case and preview</button>
        <button v-else type="submit" class="btn primary" :disabled="busy || cases.staging.value || !staged || staged.would_change === 0">{{ applyLabel }}</button>
      </div>
    </form>
  </dialog>
</template>

<style scoped>
.dlg {
  width: min(520px, calc(100vw - 32px));
  padding: 20px 22px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
}
.dlg::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
h2 {
  margin: 0 0 10px;
  font-size: 18px;
}
.mode {
  display: flex;
  gap: 16px;
  margin: 0 0 12px;
  padding: 0;
  border: 0;
  font-size: 14px;
}
.field {
  display: grid;
  gap: 4px;
  margin-bottom: 10px;
  font-size: 14px;
}
.field select,
.field input[type='text'] {
  min-height: 36px;
  padding: 0 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
}
.field select:focus-visible,
.field input:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.preview {
  min-height: 56px;
  margin: 6px 0;
  padding: 10px 12px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: color-mix(in srgb, var(--frk-ink) 3%, var(--frk-paper));
  font-size: 14px;
}
.lead {
  margin: 0 0 6px;
}
.samples {
  margin: 0;
  padding: 0;
  list-style: none;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.samples li {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.samples .subj {
  color: var(--frk-ink);
}
.hint {
  margin: 8px 0 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.problem {
  margin: 10px 0 0;
  padding: 8px 10px;
  color: var(--frk-franked);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
  font-size: 14px;
}
.actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 16px;
}
.btn {
  min-height: 36px;
  padding: 0 14px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
  cursor: pointer;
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
