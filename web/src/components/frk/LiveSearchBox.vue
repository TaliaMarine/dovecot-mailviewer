<script setup lang="ts">
// The search box of the mail screen (12 §4). The search runs when the person presses Enter, so a query half typed
// is never sent. A refusal from the server is shown under the box, in words that say where it went wrong.
import { ref, useId } from 'vue'
import { mdiClose, mdiMagnify } from '@mdi/js'

defineProps<{ modelValue: string; error: string | null; busy: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: string]; submit: []; clear: [] }>()

const input = ref<HTMLInputElement>()
const errorId = useId()
defineExpose({ focus: () => input.value?.focus() })
</script>

<template>
  <form class="search" role="search" @submit.prevent="emit('submit')">
    <div class="field" :class="{ refused: !!error }">
      <svg class="lead" viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnify" /></svg>
      <input
        ref="input"
        type="search"
        class="input"
        :value="modelValue"
        aria-label="Search mail"
        :aria-invalid="error ? 'true' : undefined"
        :aria-describedby="error ? errorId : undefined"
        :aria-busy="busy ? 'true' : undefined"
        placeholder="Search mail: from:alice has:attachment after:2025-03-01"
        autocomplete="off"
        spellcheck="false"
        @input="emit('update:modelValue', ($event.target as HTMLInputElement).value)"
      />
      <button v-if="modelValue" type="button" class="clear" aria-label="Clear the search" title="Clear the search" @click="emit('clear')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
      </button>
    </div>
    <p v-if="error" :id="errorId" class="refusal" role="alert">{{ error }}</p>
  </form>
</template>

<style scoped>
.search {
  flex: 1;
  max-width: 820px;
  min-width: 0;
  position: relative;
}
.field {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 36px;
  padding: 0 4px 0 10px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  color: var(--frk-ink-muted);
}
.field:focus-within {
  border-color: var(--frk-registered);
  outline: 2px solid color-mix(in srgb, var(--frk-registered) 35%, transparent);
  outline-offset: -1px;
}
.field.refused {
  border-color: var(--frk-franked);
}
.lead {
  flex: none;
  width: 18px;
  height: 18px;
  fill: currentColor;
}
.input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: 0;
  background: transparent;
  font: inherit;
  color: var(--frk-ink);
}
.input::placeholder {
  color: var(--frk-ink-muted);
}
.clear {
  all: unset;
  flex: none;
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  color: var(--frk-ink-muted);
}
.clear:hover {
  background: var(--frk-hover);
  color: var(--frk-ink);
}
.clear:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.clear svg {
  width: 16px;
  height: 16px;
  fill: currentColor;
}
.refusal {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  right: 0;
  z-index: 40;
  margin: 0;
  padding: 6px 10px;
  font-size: 13px;
  color: var(--frk-franked);
  background: var(--frk-paper);
  border: 1px solid var(--frk-franked);
  border-radius: var(--frk-radius-control);
}
</style>
