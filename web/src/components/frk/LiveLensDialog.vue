<script setup lang="ts">
// Saving a search as a lens (docs/spec/05 §6): the query is shown as it will be kept, and the person gives it a name.
import { nextTick, ref, useId } from 'vue'
import type { useLenses, Lens } from '@/composables/useLenses'

const props = defineProps<{ lenses: ReturnType<typeof useLenses> }>()
const emit = defineEmits<{ created: [lens: Lens] }>()

const dialog = ref<HTMLDialogElement>()
const nameInput = ref<HTMLInputElement>()
const titleId = useId()
const name = ref('')
const query = ref('')
const busy = ref(false)

/** Opens the dialog for a query. */
async function show(q: string) {
  query.value = q
  name.value = ''
  props.lenses.clearError()
  dialog.value?.showModal()
  await nextTick()
  nameInput.value?.focus()
}

async function save() {
  busy.value = true
  const made = await props.lenses.create(name.value, query.value)
  busy.value = false
  if (made) {
    dialog.value?.close()
    emit('created', made)
  }
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="lens" :aria-labelledby="titleId" aria-modal="true">
    <form @submit.prevent="save">
      <h2 :id="titleId">Save as a lens</h2>
      <p class="q">Shows: <code>{{ query }}</code></p>
      <label class="field">
        <span>Name</span>
        <input ref="nameInput" v-model="name" type="text" maxlength="100" required autocomplete="off" />
      </label>
      <p class="hint">A lens keeps the query, not the messages: it is always up to date, and it never shows ignored mail.</p>
      <p v-if="lenses.error.value" class="problem" role="alert">{{ lenses.error.value.detail || 'The lens could not be saved.' }}</p>
      <div class="actions">
        <button type="button" class="btn" @click="dialog?.close()">Cancel</button>
        <button type="submit" class="btn primary" :disabled="busy || !name.trim()">Save lens</button>
      </div>
    </form>
  </dialog>
</template>

<style scoped>
.lens {
  width: min(460px, calc(100vw - 32px));
  padding: 20px 22px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-float);
  background: var(--frk-paper);
  color: var(--frk-ink);
  box-shadow: 0 12px 40px color-mix(in srgb, var(--frk-ink) 22%, transparent);
}
.lens::backdrop {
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
.field {
  display: grid;
  gap: 4px;
  font-size: 14px;
}
.field input {
  min-height: 36px;
  padding: 0 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink);
  font: inherit;
}
.field input:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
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
</style>
