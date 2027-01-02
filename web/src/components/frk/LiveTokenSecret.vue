<script setup lang="ts">
// The secret of an access token, shown once (docs/spec/10 §3). It is kept in this window's state only while the window is open: it is
// not stored anywhere, not in the address, and it is dropped when the window closes.
import { computed, nextTick, ref, useId } from 'vue'
import { snippets } from '@/composables/tokenText'

const emit = defineEmits<{ closed: [] }>()

const dialog = ref<HTMLDialogElement>()
const titleId = useId()
const shown = ref<{ name: string; secret: string; url: string; rotated: boolean } | null>(null)
const copied = ref('')
const note = ref('')
const armed = ref(false)
const anyCopied = ref(false)

const texts = computed(() => (shown.value ? snippets(shown.value.url, shown.value.secret) : null))
const blocks = computed(() =>
  texts.value
    ? [
        { id: 'secret', label: 'The secret', text: shown.value!.secret, help: 'For a client that asks for a bearer token.' },
        { id: 'json', label: 'Settings for a client that reads an mcpServers block', text: texts.value.json, help: 'Paste it into the client’s MCP settings file.' },
        { id: 'cli', label: 'Claude Code, one line', text: texts.value.cli, help: 'Run it in a terminal.' },
        { id: 'curl', label: 'Try it with curl', text: texts.value.curl, help: 'Lists the tools this token can use.' },
      ]
    : [],
)

/** Opens the window with a secret. The caller drops its own copy of the answer. */
async function show(t: { name: string; secret: string; url: string; rotated: boolean }) {
  shown.value = t
  copied.value = ''
  note.value = ''
  armed.value = false
  anyCopied.value = false
  await nextTick()
  dialog.value?.showModal()
}

async function copy(id: string, text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copied.value = id
    anyCopied.value = true
    armed.value = false
    note.value = 'Copied'
  } catch {
    copied.value = ''
    note.value = 'The browser did not allow copying. Select the text and copy it yourself.'
  }
}

/** The first try to close before anything was copied only warns: once the window is closed the secret is gone. */
function close() {
  if (!anyCopied.value && !armed.value) {
    armed.value = true
    note.value = 'You have not copied the secret, and it cannot be shown again. Close again to leave without it.'
    return
  }
  dialog.value?.close()
}

function onCancel(e: Event) {
  if (!anyCopied.value && !armed.value) {
    e.preventDefault()
    close()
  }
}

function onClose() {
  shown.value = null // the secret leaves memory here
  copied.value = ''
  note.value = ''
  emit('closed')
}

defineExpose({ show })
</script>

<template>
  <dialog ref="dialog" class="dlg" :aria-labelledby="titleId" aria-modal="true" @cancel="onCancel" @close="onClose">
    <template v-if="shown">
      <header>
        <h2 :id="titleId">{{ shown.rotated ? 'New secret for' : 'Secret for' }} “{{ shown.name }}”</h2>
      </header>
      <p class="warning" role="note"><strong>This is the only time the secret is shown.</strong> It cannot be read again. If you lose it, rotate the token to get a new one.</p>
      <p class="hint">Treat it like a password: anyone who has it can read what this token may read, until you revoke the token.</p>
      <p class="sr-only" role="status" aria-live="polite">{{ note }}</p>
      <p v-if="note" class="note" :class="{ bad: note !== 'Copied' }" aria-hidden="true">{{ note }}</p>

      <section v-for="b in blocks" :key="b.id" class="block">
        <div class="bhead">
          <h3 :id="`${titleId}-${b.id}`">{{ b.label }}</h3>
          <button type="button" class="btn small" :aria-describedby="`${titleId}-${b.id}`" @click="copy(b.id, b.text)">{{ copied === b.id ? 'Copied' : 'Copy' }}<span class="sr-only"> {{ b.label.toLowerCase() }}</span></button>
        </div>
        <pre tabindex="0"><code>{{ b.text }}</code></pre>
        <p class="hint">{{ b.help }}</p>
      </section>

      <div class="actions"><button type="button" class="btn primary" @click="close">{{ anyCopied ? 'Done' : 'Close' }}</button></div>
    </template>
  </dialog>
</template>

<style scoped src="./tokenDialog.css" />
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
h2 {
  margin: 0;
  font-size: 18px;
  overflow-wrap: anywhere;
}
h3 {
  margin: 0;
  font-size: 14px;
}
.warning {
  margin: 10px 0 4px;
  padding: 8px 10px;
  border: 1px solid var(--frk-pending);
  border-left-width: 4px;
  border-radius: var(--frk-radius-control);
  font-size: 14px;
}
.note {
  margin: 6px 0;
  font-size: 13px;
  color: var(--frk-registered);
}
.note.bad {
  color: var(--frk-franked);
}
.block {
  margin-top: 12px;
}
.bhead {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}
pre {
  margin: 6px 0 0;
  padding: 8px 10px;
  overflow: auto;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: color-mix(in srgb, var(--frk-ink) 4%, var(--frk-paper));
  font-family: var(--frk-mono, monospace);
  font-size: 13px;
  user-select: all;
}
pre:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.block .hint {
  margin-top: 4px;
}
.actions {
  display: flex;
  justify-content: flex-end;
  margin-top: 14px;
}
</style>
