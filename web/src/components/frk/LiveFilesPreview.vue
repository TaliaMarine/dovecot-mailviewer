<script setup lang="ts">
// The right pane of the Files place (docs/spec/15 §7, §11): the open file, shown in place, and the context that the file alone does not
// have: the newest message that carried it, its labels, how often it was sent and where it sits in the other hierarchies. From here the
// person goes to the message, to the conversation, or to the file's place in another root, or labels it.
import { computed, ref, watch } from 'vue'
import { describe } from '@/api/problems'
import type { Files } from '@/composables/useFiles'
import { downloadHref } from '@/composables/useShelf'
import { pathText, ROOTS, type FileEntry, type FileLocation, type FileRoot } from '@/files/state'
import LiveFilePreview from './LiveFilePreview.vue'

const props = defineProps<{ f: Files }>()
const emit = defineEmits<{ message: [messageId: string]; thread: [threadId: number]; label: [file: FileEntry]; case: [file: FileEntry]; place: [loc: FileLocation]; scope: [] }>()

const file = computed(() => props.f.open.value)
const day = (iso: string) => new Date(iso).toLocaleDateString('en', { year: 'numeric', month: 'long', day: 'numeric' })
const who = (it: FileEntry) => (it.latest.from.name ? `${it.latest.from.name} <${it.latest.from.address}>` : it.latest.from.address || 'unknown sender')
const others = computed(() => Math.max(0, (file.value?.copies ?? 1) - 1))
const places = ref(false)
const where = (l: FileLocation) => pathText(l.root as FileRoot, l.path)
const rootName = (l: FileLocation) => ROOTS.find((r) => r.id === l.root)?.label ?? l.root
const carrying = computed(() => !!file.value && props.f.carriersOf.value === file.value.sha256)

watch(() => file.value?.sha256, () => {
  places.value = false
  props.f.closeCarriers()
})

function showPlaces(it: FileEntry) {
  if (it.paths.length === 1) emit('place', it.paths[0]!)
  else places.value = !places.value
}
const placed = (l: FileLocation) => {
  places.value = false
  emit('place', l)
}
</script>

<template>
  <section class="previewpane" aria-label="The open file">
    <div v-if="!file" class="none">
      <p v-if="f.openMissing.value" role="status">
        That file is not in this directory for this scope any more.
        <button type="button" class="link" @click="emit('scope')">Clear the scope</button>
      </p>
      <p v-else>Choose a file to see it here, with the message that carried it.</p>
    </div>
    <template v-else>
      <div class="context" aria-label="Where this file came from" role="group">
        <h2 class="subject" dir="auto">{{ file.latest.subject || '(no subject)' }}</h2>
        <dl class="facts">
          <dt>From</dt><dd dir="auto">{{ who(file) }}</dd>
          <dt>Date</dt><dd class="tnum">{{ day(file.latest.received_at) }}</dd>
          <dt v-if="file.latest.mailbox">Folder</dt><dd v-if="file.latest.mailbox">{{ file.latest.mailbox }}</dd>
          <dt>Labels</dt>
          <dd>
            <template v-if="file.labels.length"><span v-for="l in file.labels" :key="l" class="chip">{{ l }}</span></template>
            <span v-else class="dim">none yet</span>
          </dd>
          <dt>Sent</dt>
          <dd>
            <template v-if="others > 0">
              also sent in {{ others }} other {{ others === 1 ? 'message' : 'messages' }}
              <button type="button" class="link" :aria-expanded="carrying" @click="carrying ? f.closeCarriers() : f.openCarriers(file.sha256)">{{ carrying ? 'Hide them' : 'List them' }}</button>
            </template>
            <template v-else>once</template>
          </dd>
        </dl>

        <div v-if="carrying" class="carriers" role="region" aria-label="Every message that carried this file">
          <p v-if="f.carriersError.value" class="bad" role="alert">{{ describe(f.carriersError.value) }}</p>
          <p v-else-if="!f.carriers.value.length" class="dim" role="status">Loading the messages…</p>
          <ul v-else>
            <li v-for="m in f.carriers.value" :key="m.id">
              <span class="csub" dir="auto">{{ m.subject || '(no subject)' }}</span>
              <span class="dim">{{ m.from.name || m.from.address }} · {{ day(m.received_at) }} · as {{ m.filename }}</span>
              <span class="cacts">
                <button v-if="m.message_id" type="button" class="link" :aria-label="`Show message “${m.subject || '(no subject)'}”`" @click="emit('message', m.message_id)">Show message</button>
                <a v-if="downloadHref(m)" class="link" :href="downloadHref(m)!" :download="m.filename" :aria-label="`Download from “${m.subject || '(no subject)'}”`">Download</a>
              </span>
            </li>
          </ul>
        </div>

        <div class="acts" role="group" aria-label="Actions on this file">
          <button type="button" class="act" :disabled="!file.latest.message_id" @click="file.latest.message_id && emit('message', file.latest.message_id)">Show message</button>
          <button type="button" class="act" :disabled="!file.latest.thread_id" @click="file.latest.thread_id && emit('thread', file.latest.thread_id)">Show conversation</button>
          <button type="button" class="act" :aria-expanded="file.paths.length > 1 ? places : undefined" :disabled="!file.paths.length" @click="showPlaces(file)">Show in folder{{ file.paths.length > 1 ? '…' : '' }}</button>
          <button type="button" class="act" @click="emit('label', file)">Label…</button>
          <button type="button" class="act" @click="emit('case', file)">Add to a case…</button>
        </div>
        <ul v-if="places" class="places" aria-label="Where this file sits">
          <li v-for="l in file.paths" :key="`${l.root}:${l.path.join('/')}`">
            <button type="button" class="link" @click="placed(l)">{{ rootName(l) }}: {{ where(l) }}</button>
          </li>
        </ul>
      </div>

      <div v-if="file.latest.message_id" class="viewer">
        <LiveFilePreview :message-id="file.latest.message_id" :index="file.latest.attachment_index" :filename="file.filename" :mime="file.mime" :size="file.size_bytes" />
      </div>
      <p v-else class="none" role="status">No copy of the message is left on the mail server, so the file cannot be shown or downloaded.</p>
    </template>
  </section>
</template>

<style scoped>
.previewpane {
  display: flex;
  flex-direction: column;
  min-height: 0;
  height: 100%;
  overflow: auto;
  background: var(--frk-paper);
}
.none {
  margin: 16px;
  color: var(--frk-ink-muted);
}
.context {
  flex: none;
  padding: 10px 14px;
  border-bottom: 1px solid var(--frk-hairline);
  background: var(--frk-frame);
}
.subject {
  margin: 0 0 6px;
  font-size: 14px;
  overflow-wrap: anywhere;
}
.facts {
  display: grid;
  grid-template-columns: max-content 1fr;
  gap: 2px 12px;
  margin: 0 0 8px;
  font-size: 13px;
}
.facts dt {
  font-weight: 600;
}
.facts dd {
  margin: 0;
  overflow-wrap: anywhere;
}
.dim {
  color: var(--frk-ink-muted);
}
.bad {
  color: var(--frk-franked);
}
.chip {
  display: inline-block;
  margin: 0 4px 2px 0;
  padding: 0 6px;
  border: 1px solid var(--frk-hairline);
  border-radius: 10px;
  font-size: 12px;
  background: var(--frk-paper);
}
.acts {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.act {
  all: unset;
  box-sizing: border-box;
  min-height: 28px;
  padding: 0 10px;
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
  cursor: pointer;
  font-size: 13px;
}
.act:hover:not(:disabled) {
  background: var(--frk-hover);
}
.act:disabled {
  color: var(--frk-ink-muted);
  cursor: default;
}
.act:focus-visible,
.link:focus-visible {
  outline: 2px solid var(--frk-registered);
  outline-offset: 2px;
}
.link {
  all: unset;
  cursor: pointer;
  color: var(--frk-registered);
  text-decoration: underline;
}
.places,
.carriers ul {
  list-style: none;
  margin: 8px 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
  font-size: 13px;
}
.carriers {
  margin: 0 0 8px;
  max-height: 200px;
  overflow: auto;
  padding: 6px 8px;
  border: 1px solid var(--frk-hairline);
  border-radius: var(--frk-radius-control);
  background: var(--frk-paper);
}
.carriers li {
  display: flex;
  flex-direction: column;
  gap: 1px;
  padding-bottom: 4px;
  border-bottom: 1px solid var(--frk-hairline);
}
.csub {
  font-weight: 600;
}
.cacts {
  display: flex;
  gap: 10px;
}
.viewer {
  flex: 1 1 auto;
  min-height: 420px;
  display: flex;
  flex-direction: column;
}
</style>
