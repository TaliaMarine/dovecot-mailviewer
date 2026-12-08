import { computed, ref, shallowRef } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { needsConnect, problemOf, type Problem } from '@/api/problems'
import type { ListRow } from '@/components/frk/listrow'

export type MailboxInfo = components['schemas']['MailboxInfo']
export type MessageDetail = components['schemas']['MessageDetail']
type Api = ReturnType<typeof createApi>

/** One line of the live message list. */
export interface LiveRow extends ListRow {
  id: string
  hasAttachments: boolean
  /** Read in this app (G-03a). The list fills this in from the app's own state; the server's \Seen is not shown as read. */
  seen: boolean
  flagged: boolean
  answered: boolean
  /** Why the message is hidden, in words, when it is: set for the hits of the Ignored view only. */
  hiddenBy?: string
  /** The conversation the message is in, when a search said so. */
  threadId?: number
}

const PAGE = 100

// Folders in the order people look for them: Inbox, then the ones with a job, then the rest by name.
const ORDER = ['drafts', 'sent', 'archive', 'all', 'flagged', 'junk', 'trash']

export function sortMailboxes(list: readonly MailboxInfo[]): MailboxInfo[] {
  const rank = (m: MailboxInfo) => (m.name.toUpperCase() === 'INBOX' ? -1 : m.special_use ? ORDER.indexOf(m.special_use) : ORDER.length)
  return [...list].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name, 'en', { sensitivity: 'base', numeric: true }))
}

/** How deep a folder sits, and the part of its name to show. */
export function folderLabel(m: Pick<MailboxInfo, 'name' | 'delimiter'>): { depth: number; label: string } {
  if (!m.delimiter) return { depth: 0, label: m.name }
  const parts = m.name.split(m.delimiter)
  return { depth: parts.length - 1, label: parts[parts.length - 1] ?? m.name }
}

function toRow(r: components['schemas']['MessageRow']): LiveRow {
  const from = r.from?.[0]
  return {
    id: r.id,
    fromName: from?.name || from?.address || '(unknown sender)',
    subject: r.subject || '(no subject)',
    snippet: '', // previews arrive with the index; the server does not send them in the live list
    date: Date.parse(r.date) || Date.parse(r.arrived) || 0,
    hasAttachments: r.has_attachments,
    seen: r.seen,
    flagged: r.flagged,
    answered: r.answered,
  }
}

/**
 * The state of the live mail view: folders, the open folder's rows, the open message. Every request carries a
 * token, and a response that is no longer the latest is dropped, so switching folders or messages quickly can never
 * show the wrong thing.
 */
export function useLiveMail(client: Api = defaultApi) {
  const mailboxes = ref<MailboxInfo[]>([])
  const mailboxesError = ref<Problem | null>(null)
  const folder = ref('')
  const rows = shallowRef<LiveRow[]>([])
  const total = ref(0)
  const nextCursor = ref('')
  const loadingList = ref(false)
  const listError = ref<Problem | null>(null)
  const selectedId = ref<string | null>(null)
  const message = ref<MessageDetail | null>(null)
  const loadingMessage = ref(false)
  const messageError = ref<Problem | null>(null)
  /** Why changing the image setting failed, if it did. */
  const imageError = ref<Problem | null>(null)
  /** Set when the server says the mailbox must be (re)connected: the view sends the person to the connect page. */
  const connectNeeded = ref<'not-connected' | 'failed' | null>(null)

  let listToken = 0
  let messageToken = 0

  const sorted = computed(() => sortMailboxes(mailboxes.value))
  const hasMore = computed(() => nextCursor.value !== '')

  function fail(e: unknown, response?: Response): Problem {
    const p = problemOf(e, response)
    const n = needsConnect(p)
    if (n) connectNeeded.value = n
    return p
  }

  async function guarded<R>(fn: () => Promise<R>): Promise<R | { thrown: Problem }> {
    try {
      return await fn()
    } catch {
      return { thrown: { slug: 'network', status: 0, detail: '' } }
    }
  }

  async function loadMailboxes(): Promise<void> {
    mailboxesError.value = null
    const res = await guarded(() => client.GET('/mailboxes'))
    if ('thrown' in res) {
      mailboxesError.value = res.thrown
      return
    }
    if (res.data) mailboxes.value = res.data.items
    else mailboxesError.value = fail(res.error, res.response)
  }

  async function loadPage(first: boolean): Promise<void> {
    const token = ++listToken
    loadingList.value = true
    listError.value = null
    const res = await guarded(() =>
      client.GET('/messages', { params: { query: { mailbox: folder.value, cursor: first ? undefined : nextCursor.value || undefined, limit: PAGE } } }),
    )
    if (token !== listToken) return // the person has moved on: this answer is for a folder they left
    loadingList.value = false
    if ('thrown' in res) {
      listError.value = res.thrown
      return
    }
    if (!res.data) {
      const p = fail(res.error, res.response)
      if (p.slug === 'mailbox-changed' && !first) return openFolder(folder.value) // renumbered under us: start again
      listError.value = p
      return
    }
    rows.value = first ? res.data.items.map(toRow) : [...rows.value, ...res.data.items.map(toRow)]
    total.value = res.data.total
    nextCursor.value = res.data.next_cursor ?? ''
  }

  /** Opens a folder from its first page, forgetting the previous folder's rows and selection. */
  async function openFolder(name: string): Promise<void> {
    folder.value = name
    rows.value = []
    total.value = 0
    nextCursor.value = ''
    selectedId.value = null
    message.value = null
    messageError.value = null
    messageToken++
    await loadPage(true)
  }

  async function loadMore(): Promise<void> {
    if (loadingList.value || !hasMore.value) return
    await loadPage(false)
  }

  /**
   * Opens a message. `images` is the person's choice to load this message's remote images (through the server's
   * image proxy); it applies to this load only. `quiet` reloads the open message without blanking it.
   */
  async function select(id: string | null, opts: { images?: boolean; quiet?: boolean } = {}): Promise<void> {
    selectedId.value = id
    const token = ++messageToken
    if (!opts.quiet) message.value = null
    messageError.value = null
    imageError.value = null
    if (id === null) {
      loadingMessage.value = false
      return
    }
    loadingMessage.value = !opts.quiet
    const res = await guarded(() => client.GET('/messages/{id}', { params: { path: { id }, query: opts.images ? { remote_images: true } : {} } }))
    if (token !== messageToken) return
    loadingMessage.value = false
    if ('thrown' in res) messageError.value = res.thrown
    else if (res.data) message.value = res.data
    else messageError.value = fail(res.error, res.response)
  }

  /** Loads the remote images of the open message, this once. */
  async function loadImages(): Promise<void> {
    if (selectedId.value) await select(selectedId.value, { images: true, quiet: true })
  }

  /** Always load remote images from this sender (or stop doing so), then show the open message accordingly. */
  async function setSenderTrusted(address: string, trusted: boolean): Promise<void> {
    const id = selectedId.value
    if (!id) return
    imageError.value = null
    const path = { address }
    const res = await guarded(() => (trusted ? client.PUT('/image-senders/{address}', { params: { path } }) : client.DELETE('/image-senders/{address}', { params: { path } })))
    if (id !== selectedId.value) return
    if ('thrown' in res) imageError.value = res.thrown
    else if (res.error) imageError.value = fail(res.error, res.response)
    else await select(id, { images: trusted, quiet: true }) // trusted: the server loads them itself; forgotten: blocked again
  }

  /** The default folder: INBOX if there is one, else the first that can be opened. */
  function defaultFolder(): string {
    const inbox = mailboxes.value.find((m) => m.name.toUpperCase() === 'INBOX')
    return inbox?.name ?? sorted.value.find((m) => m.selectable)?.name ?? ''
  }

  return {
    mailboxes, sorted, mailboxesError, folder, rows, total, hasMore, loadingList, listError,
    selectedId, message, loadingMessage, messageError, imageError, connectNeeded,
    loadMailboxes, openFolder, loadMore, select, loadImages, setSenderTrusted, defaultFolder,
  }
}
