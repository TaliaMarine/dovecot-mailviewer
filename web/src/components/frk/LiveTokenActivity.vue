<script setup lang="ts">
// What a token has done (docs/spec/10 §3): its last calls, newest first. This is the person's own audit of it. It never holds the content
// of a message.
import { relative } from '@/composables/tokenText'
import type { TokenActivity } from '@/composables/useTokens'

defineProps<{ calls: readonly TokenActivity[]; loading: boolean }>()
const now = Date.now()
const when = (iso: string) => new Date(iso).toLocaleString('en', { dateStyle: 'medium', timeStyle: 'medium' })
</script>

<template>
  <p v-if="loading" role="status">Loading…</p>
  <p v-else-if="!calls.length" class="empty" role="status">This token has not made a call yet.</p>
  <div v-else class="scroll" role="region" aria-label="Calls of this token" tabindex="0">
    <table>
      <caption class="sr-only">The last calls this token made, newest first</caption>
      <thead>
        <tr><th scope="col">When</th><th scope="col">Tool</th><th scope="col">Arguments</th><th scope="col" class="num">Results</th><th scope="col" class="num">Time</th><th scope="col">Outcome</th></tr>
      </thead>
      <tbody>
        <tr v-for="(c, i) in calls" :key="i" :class="{ failed: !c.ok }">
          <td><time :datetime="c.at" :title="when(c.at)">{{ relative(c.at, now) }}</time></td>
          <td><code>{{ c.tool }}</code></td>
          <td class="args">{{ c.summary || '—' }}</td>
          <td class="num tnum">{{ c.results ?? '—' }}</td>
          <td class="num tnum">{{ c.latency_ms.toLocaleString('en') }} ms</td>
          <td>{{ c.ok ? 'Done' : `Failed${c.error ? `: ${c.error}` : ''}` }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped src="./tokenDialog.css" />
<style scoped>
.scroll {
  max-height: 50dvh;
  overflow: auto;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
}
table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}
th,
td {
  padding: 6px 10px;
  text-align: left;
  vertical-align: top;
  border-bottom: 1px solid var(--frk-hairline);
}
th {
  position: sticky;
  top: 0;
  background: var(--frk-paper);
  font-weight: 600;
}
.num {
  text-align: right;
  white-space: nowrap;
}
.args {
  max-width: 260px;
  overflow-wrap: anywhere;
  color: var(--frk-ink-muted);
}
code {
  font-family: var(--frk-mono, monospace);
  font-size: 12px;
}
tr.failed td {
  color: var(--frk-franked);
}
tr.failed td:last-child {
  font-weight: 600;
}
.empty {
  color: var(--frk-ink-muted);
}
</style>
