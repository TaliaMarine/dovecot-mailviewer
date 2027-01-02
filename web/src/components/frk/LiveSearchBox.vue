<script setup lang="ts">
// The search box of the mail screen (12 §4). The search runs when the person presses Enter, so a query half typed
// is never sent. A refusal from the server is shown under the box, in words that say where it went wrong.
import { computed, onBeforeUnmount, ref, useId, watch } from 'vue'
import { mdiClose, mdiMagnify } from '@mdi/js'
import { completeTerm, termBeingTyped } from '@/search/terms'
import type { Completion } from '@/search/suggest'
import type { TypedTerm } from '@/search/terms'

const props = defineProps<{
  modelValue: string
  error: string | null
  busy: boolean
  /** What could finish the term being typed. Without it the box offers nothing. */
  suggest?: (term: TypedTerm) => Promise<Completion[]>
  /** What the box is called, for a screen reader, when it is not the mail search (the Files place has a box of its own). */
  label?: string
  placeholder?: string
}>()
const emit = defineEmits<{ 'update:modelValue': [value: string]; submit: []; clear: []; help: [] }>()

const input = ref<HTMLInputElement>()
const errorId = useId()
const listId = useId()
defineExpose({
  focus: () => input.value?.focus(),
  /** Focuses the box with part of its text selected: where a chip being edited is. */
  select: (from: number, to: number) => {
    input.value?.focus()
    input.value?.setSelectionRange(from, to)
  },
})

// Suggestions for the term being typed. They come after a short pause, and an answer for text that has changed since is
// dropped, so a slow one can never offer what no longer fits.
const items = ref<Completion[]>([])
const active = ref(-1)
const open = ref(false)
let timer = 0
let ticket = 0
const optionId = (i: number) => `${listId}-${i}`
const activeId = computed(() => (open.value && active.value >= 0 ? optionId(active.value) : undefined))

function close() {
  open.value = false
  active.value = -1
}

watch(
  () => props.modelValue,
  () => {
    window.clearTimeout(timer)
    timer = window.setTimeout(async () => {
      const mine = ++ticket
      const term = termBeingTyped(props.modelValue)
      // Only while the person is typing in the box: text put there by a lens or a facet is not theirs to complete.
      if (!term || !props.suggest || document.activeElement !== input.value) return close()
      const got = await props.suggest(term)
      if (mine !== ticket) return
      items.value = got
      active.value = -1
      open.value = got.length > 0
    }, 120)
  },
)
onBeforeUnmount(() => window.clearTimeout(timer))

/** Searching ends the typing: nothing already asked for may open a list over the results. */
function submit() {
  window.clearTimeout(timer)
  ticket++
  close()
  emit('submit')
}

function accept(c: Completion) {
  const term = termBeingTyped(props.modelValue)
  if (!term) return close()
  ticket++ // what was asked for the old text no longer applies
  close()
  emit('update:modelValue', completeTerm(props.modelValue, term, c.completion, c.endsTerm))
  input.value?.focus()
}

function onKey(e: KeyboardEvent) {
  if (!open.value) return
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault()
    const n = items.value.length
    active.value = e.key === 'ArrowDown' ? (active.value + 1) % n : (active.value - 1 + n) % n
  } else if (e.key === 'Enter' && active.value >= 0) {
    e.preventDefault() // Enter takes the suggestion that was chosen; it runs the search only when none was
    accept(items.value[active.value]!)
  } else if (e.key === 'Tab' && !e.shiftKey) {
    e.preventDefault()
    accept(items.value[Math.max(0, active.value)]!)
  } else if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    close()
  }
}
</script>

<template>
  <form class="search" role="search" :aria-label="label" @submit.prevent="submit">
    <div class="field" :class="{ refused: !!error }">
      <svg class="lead" viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiMagnify" /></svg>
      <input
        ref="input"
        type="search"
        class="input"
        :value="modelValue"
        :aria-label="label ?? 'Search mail'"
        :aria-invalid="error ? 'true' : undefined"
        :aria-describedby="error ? errorId : undefined"
        :aria-busy="busy ? 'true' : undefined"
        aria-autocomplete="list"
        :aria-controls="open ? listId : undefined"
        :aria-activedescendant="activeId"
        :placeholder="placeholder ?? 'Search mail: from:alice has:attachment after:2025-03-01'"
        autocomplete="off"
        spellcheck="false"
        @input="emit('update:modelValue', ($event.target as HTMLInputElement).value)"
        @keydown="onKey"
        @blur="close"
      />
      <button v-if="modelValue" type="button" class="clear" aria-label="Clear the search" title="Clear the search" @click="emit('clear')">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
      </button>
    </div>
    <ul v-if="open" :id="listId" class="suggestions" role="listbox" aria-label="Suggestions">
      <li
        v-for="(c, i) in items"
        :id="optionId(i)"
        :key="c.id"
        role="option"
        :aria-selected="i === active"
        class="option"
        :class="{ on: i === active }"
        @mousedown.prevent="accept(c)"
      >
        <span class="label">{{ c.label }}</span>
        <span v-if="c.hint" class="hint">{{ c.hint }}</span>
        <span v-if="c.count !== undefined" class="count tnum">{{ c.count.toLocaleString('en') }}</span>
      </li>
    </ul>
    <p class="sr-only" role="status">{{ open ? `${items.length} ${items.length === 1 ? 'suggestion' : 'suggestions'}` : '' }}</p>
    <p v-if="error" :id="errorId" class="refusal" role="alert">{{ error }} <button type="button" class="helplink" @mousedown.prevent @click="emit('help')">Search help</button></p>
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
.suggestions {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  right: 0;
  z-index: 45;
  margin: 0;
  padding: 4px;
  list-style: none;
  max-height: 320px;
  overflow-y: auto;
  background: var(--frk-paper);
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  box-shadow: 0 8px 24px color-mix(in srgb, var(--frk-ink) 18%, transparent);
}
.option {
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 6px 8px;
  border-radius: var(--frk-radius-control);
  font-size: 14px;
  cursor: pointer;
}
.option:hover,
.option.on {
  background: var(--frk-select);
}
.option .label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.option .hint,
.option .count {
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.helplink {
  all: unset;
  color: var(--frk-registered);
  text-decoration: underline;
  cursor: pointer;
}
.helplink:focus-visible {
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
