<script setup lang="ts">
// Making a rule apply (docs/spec/06 §8, IGN-3). The rule is shown with what it would hide: how many shown messages, a
// sample, and the folders. Nothing is hidden until the person confirms, and the dialog says so.
import { computed, nextTick, ref, useId } from 'vue'
import type { useIgnore, RulePreview } from '@/composables/useIgnore'

const props = defineProps<{ ignore: ReturnType<typeof useIgnore> }>()
const emit = defineEmits<{ created: [] }>()

const dialog = ref<HTMLDialogElement>()
const titleId = useId()
const query = ref('')
const preview = ref<RulePreview | null>(null)
const busy = ref(false)

const fmt = (n: number) => n.toLocaleString('en')
const when = (iso: string) => new Date(iso).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' })
const folders = computed(() => (preview.value?.mailboxes ?? []).join(', '))

/** Opens the dialog for a query and counts what it would hide. */
async function show(q: string) {
  query.value = q
  preview.value = null
  props.ignore.clearError()
  dialog.value?.showModal()
  busy.value = true
  preview.value = await props.ignore.preview(q)
  busy.value = false
  await nextTick()
  dialog.value?.querySelector<HTMLElement>('[data-autofocus]')?.focus()
}

async function confirm() {
  busy.value = true
  const made = await props.ignore.createRule(query.value)
  busy.value = false
  if (made) {
    dialog.value?.close()
    emit('created')
  }
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="rule" :aria-labelledby="titleId" aria-modal="true">
    <h2 :id="titleId">Ignore these from now on?</h2>
    <p class="q">Rule: <code>{{ query }}</code></p>

    <template v-if="preview">
      <p v-if="preview.count === 0" class="count">Nothing new would be hidden. Every message this matches is hidden already, or is not shown.</p>
      <template v-else>
        <p class="count"><strong class="tnum">{{ fmt(preview.count) }}</strong> {{ preview.count === 1 ? 'message' : 'messages' }} would be hidden, in {{ folders }}.</p>
        <p class="hint">Hidden mail stays out of search, counts, the timeline and the folders. It is kept, and shown in the Ignored view, where each message can be shown again.</p>
        <ul v-if="preview.sample.length" class="sample" aria-label="A sample of what would be hidden, newest first">
          <li v-for="(m, i) in preview.sample" :key="i">
            <span class="subj">{{ m.subject || '(no subject)' }}</span>
            <span class="who">{{ m.from.name || m.from.address }}</span>
            <time class="when tnum" :datetime="m.received_at">{{ when(m.received_at) }}</time>
          </li>
        </ul>
      </template>
    </template>
    <p v-else-if="busy" class="count" role="status">Counting…</p>

    <p v-if="ignore.error.value" class="problem" role="alert">{{ ignore.error.value.detail || 'That rule could not be checked.' }}</p>

    <form method="dialog" class="actions">
      <button type="submit" value="cancel" class="btn">Cancel</button>
      <button
        type="button"
        class="btn primary"
        data-autofocus
        :disabled="busy || !preview || preview.count === 0"
        @click="confirm"
      >
        {{ preview && preview.count > 0 ? `Ignore ${fmt(preview.count)} from now on` : 'Ignore from now on' }}
      </button>
    </form>
  </dialog>
</template>

<style scoped>
.rule {
  width: min(560px, calc(100vw - 32px));
  padding: 20px 22px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
}
.rule::backdrop {
  background: color-mix(in srgb, var(--frk-ink) 35%, transparent);
}
h2 {
  margin: 0 0 8px;
  font-size: 18px;
}
.q {
  margin: 0 0 12px;
  font-size: 14px;
  color: var(--frk-ink-muted);
  word-break: break-word;
}
code {
  font-family: var(--frk-mono);
  color: var(--frk-ink);
}
.count {
  margin: 0 0 6px;
  font-size: 15px;
}
.hint {
  margin: 0 0 10px;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.sample {
  list-style: none;
  margin: 0 0 12px;
  padding: 0;
  max-height: 240px;
  overflow-y: auto;
  border-top: 1px solid var(--frk-hairline);
}
.sample li {
  display: grid;
  grid-template-columns: 1fr auto;
  gap: 2px 12px;
  padding: 7px 2px;
  border-bottom: 1px solid var(--frk-hairline);
  font-size: 14px;
}
.subj {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.who {
  grid-column: 1;
  font-size: 13px;
  color: var(--frk-ink-muted);
}
.when {
  grid-row: 1 / span 2;
  grid-column: 2;
  font-size: 12px;
  color: var(--frk-ink-muted);
  text-align: right;
}
.problem {
  margin: 8px 0;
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
  margin-top: 14px;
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
</style>
