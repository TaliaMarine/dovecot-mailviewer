<script setup lang="ts">
// Reader pane (12 §4, §5). The body is rendered in a sandboxed iframe: same-origin so the parent can
// measure it, but without allow-scripts, so nothing inside can execute.
import { computed, ref, watch } from 'vue'
import { mdiArrowLeft, mdiEmailOutline, mdiEmailOpenOutline, mdiPaperclip, mdiCheck, mdiClose } from '@mdi/js'
import { bodyHtml, formatSize, type Msg } from '@/prototype/data'
import { cleanForFrame, frameDocument, hostOf, FRAME_SANDBOX } from '@/mail/frame'
import { useMailFrame } from '@/composables/useMailFrame'
import { useMailStore } from '@/stores/mail'

const props = defineProps<{ msg: Msg; showBack: boolean }>()
const emit = defineEmits<{ back: [] }>()
const store = useMailStore()

const imagesAllowed = ref(false)
const suggestionDismissed = ref(false)
watch(
  () => props.msg.id,
  () => {
    imagesAllowed.value = false
    suggestionDismissed.value = false
  },
)

const hasRemoteImages = computed(() => props.msg.bundle === 'newsletters')
const read = computed(() => store.isRead(props.msg))
const tags = computed(() => store.tagsOf(props.msg))
// An AI suggestion stays amber and dashed until a person decides (12 §1.1). It's a mock here.
const suggestion = computed(() =>
  props.msg.bundle === 'receipts' && props.msg.date > Date.UTC(2025, 0, 1) && !tags.value.includes('2025-taxes') && !suggestionDismissed.value ? '2025-taxes' : null,
)

// The frame itself (CSP, sandbox, link handling) is shared with the live reader: see mail/frame.ts.
const html = computed(() => frameDocument(cleanForFrame(bodyHtml(props.msg)), { showDemoRemoteImages: imagesAllowed.value }))
const { setFrame, hoverUrl, blockedNote, frameHeight, onLoad } = useMailFrame({ navigate: false })

const full = new Intl.DateTimeFormat('en-GB', { dateStyle: 'full', timeStyle: 'short' })

</script>

<template>
  <article class="reader" :aria-label="`Message: ${msg.subject}`">
    <header class="head">
      <div class="bar">
        <button v-if="showBack" type="button" class="icon-btn" aria-label="Back to list (Esc)" @click="emit('back')">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiArrowLeft" /></svg>
        </button>
        <h1 class="subject" dir="auto">{{ msg.subject }}</h1>
        <button type="button" class="icon-btn" :aria-label="read ? 'Mark as unread in this app (m)' : 'Mark as read in this app (m)'" :title="read ? 'Mark as unread (m). Only in this app.' : 'Mark as read (m). Only in this app.'" @click="store.toggleRead(msg)">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="read ? mdiEmailOpenOutline : mdiEmailOutline" /></svg>
        </button>
      </div>
      <p class="meta">
        <span class="who" dir="auto">{{ msg.fromName }}</span>
        <span class="addr">&lt;{{ msg.fromEmail }}&gt;</span>
        <span class="to">to you</span>
      </p>
      <p class="meta dim tnum">
        <time :datetime="new Date(msg.date).toISOString()">{{ full.format(new Date(msg.date)) }}</time>
        · {{ msg.mailbox }}<template v-if="msg.thread > 1"> · {{ msg.thread }} in thread</template>
      </p>

      <div class="tags" role="group" aria-label="Tags">
        <span v-for="t in tags" :key="t" class="tag">{{ t }}</span>
        <span v-if="suggestion" class="tag suggest" role="group" :aria-label="`Suggested tag ${suggestion}, awaiting your decision`">
          {{ suggestion }}
          <span class="state">suggested</span>
          <button type="button" class="mini" aria-label="Accept suggested tag" @click="store.acceptTag(msg, suggestion)">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiCheck" /></svg>
          </button>
          <button type="button" class="mini" aria-label="Dismiss suggested tag" @click="suggestionDismissed = true">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiClose" /></svg>
          </button>
        </span>
      </div>
    </header>

    <div v-if="hasRemoteImages && !imagesAllowed" class="notice" role="status">
      <span>Remote images are blocked.</span>
      <button type="button" class="link" @click="imagesAllowed = true">Load images for this message</button>
    </div>

    <ul v-if="msg.attachments.length" class="atts" aria-label="Attachments">
      <li v-for="a in msg.attachments" :key="a.name">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path :d="mdiPaperclip" /></svg>
        <span class="name">{{ a.name }}</span>
        <span class="size tnum">{{ formatSize(a.size) }}</span>
      </li>
    </ul>

    <div class="body">
      <iframe
        :ref="setFrame"
        title="Message body"
        :sandbox="FRAME_SANDBOX"
        referrerpolicy="no-referrer"
        :srcdoc="html"
        :style="{ height: `${frameHeight}px` }"
        @load="onLoad"
      />
    </div>

    <div v-if="hoverUrl || blockedNote" class="linkchip" role="status">
      <template v-if="blockedNote">Prototype: not opening </template>
      <strong>{{ hostOf(blockedNote ?? hoverUrl!).host }}</strong><span class="rest">{{ hostOf(blockedNote ?? hoverUrl!).rest }}</span>
    </div>
  </article>
</template>

<style scoped>
.reader {
  position: relative;
  height: 100%;
  overflow: auto;
  background: var(--frk-paper);
}
.head {
  padding: 12px 20px 8px;
  border-bottom: 1px solid var(--frk-hairline);
}
.bar {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}
.subject {
  flex: 1;
  min-width: 0;
  margin: 0;
  font-size: 19px;
  line-height: 1.3;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.icon-btn {
  all: unset;
  flex: none;
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: var(--frk-radius-control);
  cursor: pointer;
  color: var(--frk-ink-muted);
}
.icon-btn:hover {
  background: var(--frk-hover);
  color: var(--frk-ink);
}
.icon-btn:focus-visible,
.mini:focus-visible,
.link:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
svg {
  width: 20px;
  height: 20px;
  fill: currentColor;
}
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0 8px;
  margin: 4px 0 0;
  font-size: 13px;
}
.meta.dim,
.addr {
  color: var(--frk-ink-muted);
}
.who {
  font-weight: 600;
}
.to {
  color: var(--frk-ink-muted);
}
.to::before {
  content: '→ ';
}
.tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 8px;
  min-height: 0;
}
.tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 22px;
  padding: 0 8px;
  font-size: 12px;
  border-radius: var(--frk-radius-control);
  background: var(--frk-select);
  color: var(--frk-registered);
}
/* AI output is marked by state, not by a colour of its own: amber and dashed until accepted. */
.tag.suggest {
  background: transparent;
  color: var(--frk-pending);
  outline: 1px dashed var(--frk-pending);
  outline-offset: -1px;
  padding-right: 2px;
}
.state {
  font-style: italic;
}
.mini {
  all: unset;
  display: grid;
  place-items: center;
  width: 20px;
  height: 20px;
  border-radius: var(--frk-radius-mark);
  cursor: pointer;
}
.mini:hover {
  background: color-mix(in srgb, var(--frk-pending) 18%, transparent);
}
.mini svg {
  width: 14px;
  height: 14px;
}
.notice {
  display: flex;
  gap: 12px;
  align-items: center;
  margin: 12px 20px 0;
  padding: 8px 12px;
  font-size: 13px;
  color: var(--frk-pending);
  outline: 1px dashed var(--frk-pending);
  outline-offset: -1px;
  border-radius: var(--frk-radius-control);
}
.link {
  all: unset;
  cursor: pointer;
  color: var(--frk-registered);
  text-decoration: underline;
}
.atts {
  list-style: none;
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 12px 20px 0;
  padding: 0;
}
.atts li {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  background: var(--frk-frame);
  border-radius: var(--frk-radius-control);
  font-size: 13px;
}
.atts svg {
  width: 16px;
  height: 16px;
  color: var(--frk-ink-muted);
}
.size {
  color: var(--frk-ink-muted);
}
.body {
  padding: 16px 20px 0;
}
iframe {
  display: block;
  width: 100%;
  max-width: 72ch;
  border: 0;
  background: var(--frk-paper);
}
.linkchip {
  position: sticky;
  bottom: 0;
  margin-top: 8px;
  display: inline-block;
  max-width: 100%;
  box-sizing: border-box;
  padding: 4px 10px;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  background: var(--frk-frame);
  border-top: 1px solid var(--frk-hairline);
  border-right: 1px solid var(--frk-hairline);
  border-radius: 0 var(--frk-radius-control) 0 0;
}
.rest {
  color: var(--frk-ink-muted);
}
</style>
