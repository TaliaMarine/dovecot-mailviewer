<script setup lang="ts">
// Recent exports in the sidebar (docs/spec/09): how far each one is, and a download when it is ready.
import { mdiClose } from '@mdi/js'
import { EXPORT_FORMATS, exportDownloadUrl, type Export } from '@/composables/useExports'

defineProps<{ exports: readonly Export[] }>()
const emit = defineEmits<{ remove: [item: Export] }>()
const fmt = (n: number) => n.toLocaleString('en')
const size = (b: number) => (b >= 1 << 20 ? `${(b / (1 << 20)).toFixed(1)} MB` : `${Math.max(1, Math.round(b / 1024))} KB`)
const label = (x: Export) => EXPORT_FORMATS.find((f) => f.id === x.format)?.label ?? x.format
</script>

<template>
  <nav v-if="exports.length" class="exports" aria-label="Exports">
    <h2>Exports</h2>
    <ul>
      <li v-for="x in exports" :key="x.id" class="row">
        <div class="body">
          <span class="what">{{ label(x) }}</span>
          <span v-if="x.state === 'queued' || x.state === 'running'" class="state" role="status">
            {{ x.state === 'queued' ? 'Waiting…' : `Writing ${fmt(x.done)} of ${fmt(x.total)}…` }}
          </span>
          <span v-else-if="x.state === 'failed'" class="state bad">Failed: {{ x.error || 'it could not be written' }}</span>
          <span v-else class="state">
            <a :href="exportDownloadUrl(x.id)" download :aria-label="`Download ${x.filename}, ${size(x.size_bytes ?? 0)}`">Download</a>
            · {{ fmt(x.done) }} {{ x.done === 1 ? 'message' : 'messages' }}, {{ size(x.size_bytes ?? 0) }}<template v-if="x.missing > 0">, {{ fmt(x.missing) }} no longer on the server</template>
          </span>
        </div>
        <button type="button" class="rm" :aria-label="`Remove the ${label(x)} export`" :title="x.state === 'done' ? 'Delete the file' : 'Remove'" @click="emit('remove', x)">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
        </button>
      </li>
    </ul>
  </nav>
</template>

<style scoped>
.exports {
  padding: 4px 8px 0;
}
h2 {
  margin: 12px 8px 4px;
  font-size: 12px;
  font-weight: 600;
  color: var(--frk-ink-muted);
}
ul {
  list-style: none;
  margin: 0;
  padding: 0;
}
.row {
  display: flex;
  align-items: flex-start;
  gap: 4px;
  padding: 4px 4px 4px 8px;
  border-radius: var(--frk-radius-control);
}
.body {
  flex: 1;
  min-width: 0;
  display: grid;
  font-size: 13px;
}
.what {
  font-weight: 600;
}
.state {
  color: var(--frk-ink-muted);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.state.bad {
  color: var(--frk-franked);
}
.state a {
  color: var(--frk-registered);
}
.rm {
  all: unset;
  flex: none;
  display: grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  color: var(--frk-ink-muted);
}
.rm:hover {
  background: var(--frk-hover);
  color: var(--frk-ink);
}
.rm:focus-visible,
.state a:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 1px;
}
.rm svg {
  width: 14px;
  height: 14px;
  fill: currentColor;
}
</style>
