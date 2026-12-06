import { computed, ref, shallowRef } from 'vue'
import { defineStore } from 'pinia'
import { useStorage } from '@vueuse/core'
import { generateMailbox, runQuery, type Chip, type Msg } from '@/prototype/data'

export type Density = 'comfortable' | 'compact'
export type Layout = 'side' | 'bottom' | 'list'

/** UI state (12 §9). Server state will move to vue-query once the API exists. */
export const useMailStore = defineStore('mail', () => {
  const all = shallowRef<readonly Msg[]>(generateMailbox())

  const chips = ref<Chip[]>([])
  const text = ref('')
  const selectedId = ref<number | null>(null)

  // App-only read state (G-03a). Never written to IMAP.
  const readOverride = ref(new Map<number, boolean>())
  const isRead = (m: Msg): boolean => readOverride.value.get(m.id) ?? !m.unread
  function toggleRead(m: Msg) {
    readOverride.value = new Map(readOverride.value).set(m.id, !isRead(m))
  }
  function markRead(m: Msg) {
    if (!isRead(m)) readOverride.value = new Map(readOverride.value).set(m.id, true)
  }

  // Tags the user accepted from a suggestion in this session.
  const acceptedTags = ref(new Map<number, string[]>())
  function acceptTag(m: Msg, tag: string) {
    acceptedTags.value = new Map(acceptedTags.value).set(m.id, [...(acceptedTags.value.get(m.id) ?? []), tag])
  }
  const tagsOf = (m: Msg): string[] => [...m.tags, ...(acceptedTags.value.get(m.id) ?? [])]

  const density = useStorage<Density>('frk.density', 'comfortable')
  const layout = useStorage<Layout>('frk.layout', 'side')
  const sidebarWidth = useStorage('frk.w.sidebar', 272)
  const listWidth = useStorage('frk.w.list', 520)
  const listHeight = useStorage('frk.h.list', 360)
  const sidebarOpen = useStorage('frk.sidebar.open', true)

  const results = computed(() => runQuery(all.value, chips.value, text.value, isRead))
  const selected = computed(() => (selectedId.value == null ? null : (all.value.find((m) => m.id === selectedId.value) ?? null)))

  const hasQuery = computed(() => chips.value.length > 0 || text.value.trim() !== '')

  function setChips(next: Chip[], freeText = '') {
    chips.value = next
    text.value = freeText
  }
  function clearQuery() {
    setChips([])
  }
  /** Toggle a chip: add it, or remove it when an identical one is already there. */
  function toggleChip(c: Chip) {
    const i = chips.value.findIndex((x) => x.key === c.key && x.value === c.value && x.negate === c.negate)
    chips.value = i >= 0 ? chips.value.filter((_, j) => j !== i) : [...chips.value, c]
  }

  return {
    all, chips, text, selectedId, selected, results, hasQuery,
    isRead, toggleRead, markRead, tagsOf, acceptTag,
    density, layout, sidebarWidth, listWidth, listHeight, sidebarOpen,
    setChips, clearQuery, toggleChip,
  }
})
