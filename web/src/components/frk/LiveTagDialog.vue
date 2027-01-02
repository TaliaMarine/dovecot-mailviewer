<script setup lang="ts">
// Tagging a selection (docs/spec/06 §1, 12 §7): choose to add or remove a tag, read what it would do (how many messages, how many
// would change, a few samples, where they are), and apply. A selection of more than 1,000 messages names its count on the button.
import { computed, nextTick, ref, useId, watch } from 'vue'
import { CONFIRM_OVER, type Batch, type BulkKind, type Selection, type useTags } from '@/composables/useTags'

const props = defineProps<{ tags: ReturnType<typeof useTags> }>()
const emit = defineEmits<{ applied: [batch: Batch] }>()

const NEW = '__new__'
const dialog = ref<HTMLDialogElement>()
const nameInput = ref<HTMLInputElement>()
const titleId = useId()
const label = ref('')
const selection = ref<Selection>({})
const kind = ref<BulkKind>('tag.add')
const chosen = ref<string>(NEW)
const newName = ref('')
const busy = ref(false)
const fmt = (n: number) => n.toLocaleString('en')

const staged = computed(() => props.tags.staged.value)
const existing = computed(() => props.tags.tags.value)
const big = computed(() => (staged.value?.matched ?? 0) > CONFIRM_OVER)
/** Why some of the selection would not change: they already have the tag, or never had it. */
const unchangedNote = computed(() => {
  const b = staged.value
  if (!b || b.would_change >= b.matched) return ''
  return ` (${fmt(b.matched - b.would_change)} ${kind.value === 'tag.add' ? 'already have' : 'do not have'} the tag)`
})

/** Opens the dialog for a selection, described in words ("1,204 messages that match this search"). */
async function show(target: { label: string; selection: Selection }) {
  label.value = target.label
  selection.value = target.selection
  kind.value = 'tag.add'
  newName.value = ''
  props.tags.discard()
  dialog.value?.showModal()
  await props.tags.load()
  chosen.value = existing.value[0]?.name ?? NEW
  await nextTick()
  if (chosen.value === NEW) nameInput.value?.focus()
}

// What the choice would do is worked out as soon as there is a choice, and again when it changes.
watch([kind, chosen], () => {
  if (!dialog.value?.open) return
  if (chosen.value === NEW) return props.tags.discard()
  void props.tags.stage(selection.value, kind.value, chosen.value)
})
async function makeAndPreview() {
  busy.value = true
  const made = await props.tags.create(newName.value.trim())
  busy.value = false
  if (made) {
    chosen.value = made.name
    kind.value = 'tag.add'
    void props.tags.stage(selection.value, 'tag.add', made.name)
  }
}

async function apply() {
  if (!staged.value) return
  busy.value = true
  const done = await props.tags.apply(staged.value.id)
  busy.value = false
  if (done) {
    props.tags.discard()
    dialog.value?.close()
    emit('applied', done)
  }
}

function close() {
  props.tags.discard()
  dialog.value?.close()
}

const verb = computed(() => (kind.value === 'tag.add' ? 'Add' : 'Remove'))
const applyLabel = computed(() => {
  const n = staged.value?.matched ?? 0
  return big.value ? `${verb.value} for ${fmt(n)} messages` : verb.value
})

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="tagdlg" :aria-labelledby="titleId" aria-modal="true" @close="props.tags.discard()">
    <form @submit.prevent="chosen === NEW ? makeAndPreview() : apply()">
      <h2 :id="titleId">Tag {{ label }}</h2>

      <fieldset class="mode">
        <legend class="sr-only">What to do</legend>
        <label><input v-model="kind" type="radio" value="tag.add" /> Add a tag</label>
        <label><input v-model="kind" type="radio" value="tag.remove" :disabled="!existing.length" /> Remove a tag</label>
      </fieldset>

      <label class="field">
        <span>Tag</span>
        <select v-model="chosen">
          <option v-for="t in existing" :key="t.id" :value="t.name">{{ t.name }} ({{ fmt(t.count) }})</option>
          <option v-if="kind === 'tag.add'" :value="NEW">New tag…</option>
        </select>
      </label>
      <label v-if="chosen === NEW && kind === 'tag.add'" class="field">
        <span>Name of the new tag</span>
        <input ref="nameInput" v-model="newName" type="text" maxlength="128" autocomplete="off" required />
      </label>

      <div class="preview" role="status" aria-live="polite">
        <template v-if="tags.staging.value">Counting…</template>
        <template v-else-if="staged">
          <p class="lead">
            <strong>{{ fmt(staged.would_change) }}</strong> of {{ fmt(staged.matched) }} messages would change{{ unchangedNote }}.
          </p>
          <ul v-if="staged.samples.length" class="samples" aria-label="Examples">
            <li v-for="s in staged.samples" :key="s.id"><span class="subj">{{ s.subject || '(no subject)' }}</span> <span class="from">{{ s.from.name || s.from.address }}</span></li>
          </ul>
          <p v-if="staged.by_folder.length" class="folders">
            <template v-for="(f, i) in staged.by_folder" :key="f.name">{{ i ? ' · ' : '' }}{{ f.name }} {{ fmt(f.count) }}</template>
          </p>
        </template>
        <template v-else-if="chosen === NEW">Name the tag to see what it would do.</template>
      </div>
      <p class="hint">Tags stay in this app. Nothing is written to your mail server, and you can undo this for 24 hours.</p>
      <p v-if="tags.error.value" class="problem" role="alert">{{ tags.error.value.detail || 'That did not work.' }}</p>

      <div class="actions">
        <button type="button" class="btn" @click="close">Cancel</button>
        <button v-if="chosen === NEW" type="submit" class="btn primary" :disabled="busy || !newName.trim()">Make the tag and preview</button>
        <button v-else type="submit" class="btn primary" :disabled="busy || tags.staging.value || !staged || staged.would_change === 0">{{ applyLabel }}</button>
      </div>
    </form>
  </dialog>
</template>

<style scoped>
.tagdlg {
  width: min(520px, calc(100vw - 32px));
  padding: 20px 22px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
}
.tagdlg::backdrop {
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
  margin: 0 0 6px;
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
.folders {
  margin: 0;
  font-size: 13px;
  color: var(--frk-ink-muted);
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
