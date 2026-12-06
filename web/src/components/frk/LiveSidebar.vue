<script setup lang="ts">
import { mdiArchiveOutline, mdiDeleteOutline, mdiEmailOutline, mdiFileEditOutline, mdiFolderOutline, mdiInbox, mdiSendOutline, mdiAlertOctagonOutline } from '@mdi/js'
import { folderLabel, type MailboxInfo } from '@/composables/useLiveMail'

defineProps<{ mailboxes: readonly MailboxInfo[]; current: string }>()
const emit = defineEmits<{ open: [name: string] }>()

const ICONS: Record<string, string> = {
  archive: mdiArchiveOutline, sent: mdiSendOutline, trash: mdiDeleteOutline, junk: mdiAlertOctagonOutline, drafts: mdiFileEditOutline, all: mdiEmailOutline,
}
const icon = (m: MailboxInfo) => (m.name.toUpperCase() === 'INBOX' ? mdiInbox : (m.special_use && ICONS[m.special_use]) || mdiFolderOutline)
const fmt = (n: number) => n.toLocaleString('en')
</script>

<template>
  <nav class="side" aria-label="Folders">
    <h2>Folders</h2>
    <ul>
      <li v-for="m in mailboxes" :key="m.name">
        <button
          type="button"
          class="item"
          :class="{ on: m.name === current }"
          :style="{ paddingLeft: `${8 + folderLabel(m).depth * 16}px` }"
          :aria-current="m.name === current ? 'page' : undefined"
          :disabled="!m.selectable"
          @click="emit('open', m.name)"
        >
          <svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path :d="icon(m)" /></svg>
          <span class="lbl">{{ folderLabel(m).label }}</span>
          <span v-if="m.unseen > 0" class="n tnum" :aria-label="`${m.unseen} unseen on the server`">{{ fmt(m.unseen) }}</span>
        </button>
      </li>
    </ul>
    <p class="note">Counts and the unread dot show the mail server's own state. Franking never changes it.</p>
  </nav>
</template>

<style scoped>
.side {
  height: 100%;
  overflow: auto;
  padding: 8px 8px 24px;
  background: var(--frk-frame);
  box-sizing: border-box;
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
.item {
  all: unset;
  box-sizing: border-box;
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 30px;
  padding: 0 8px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  position: relative;
}
.item:hover:not(:disabled) {
  background: var(--frk-hover);
}
.item:disabled {
  opacity: 0.55;
  cursor: default;
}
.item.on {
  background: var(--frk-select);
  font-weight: 600;
}
.item.on::before {
  content: '';
  position: absolute;
  left: 0;
  top: 6px;
  bottom: 6px;
  width: 2px;
  border-radius: var(--frk-radius-mark);
  background: var(--frk-registered);
}
.item:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: -2px;
}
.ic {
  width: 18px;
  height: 18px;
  fill: currentColor;
  flex: none;
  color: var(--frk-ink-muted);
}
.lbl {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.n {
  flex: none;
  font-size: 12px;
  color: var(--frk-ink-muted);
}
.note {
  margin: 16px 8px 0;
  font-size: 12px;
  line-height: 1.45;
  color: var(--frk-ink-muted);
}
</style>
