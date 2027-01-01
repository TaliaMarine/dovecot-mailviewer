import { onBeforeUnmount, ref } from 'vue'
import { api as defaultApi, type createApi } from '@/api/client'
import type { components } from '@/api/schema'
import { problemOf, type Problem } from '@/api/problems'

type Api = ReturnType<typeof createApi>
export type Export = components['schemas']['Export']
export type ExportFormat = Export['format']
export type ExportOptions = components['schemas']['ExportOptions']
/** How the attachments zip is laid out. */
export type AttachmentLayout = NonNullable<ExportOptions['layout']>

/** The formats an export can be written in, as the dialog describes them. */
export const EXPORT_FORMATS: { id: ExportFormat; label: string; hint: string }[] = [
  { id: 'eml-zip', label: 'ZIP of .eml files', hint: 'One file per message, byte for byte what your mail server holds. Opens in any mail program.' },
  { id: 'mbox', label: 'One MBOX file', hint: 'All the messages in a single file, which most mail programs can import.' },
  { id: 'csv', label: 'CSV (a spreadsheet)', hint: 'Date, sender, recipients, subject, folder, size and tags. No message text.' },
  { id: 'json', label: 'JSON', hint: 'The same details as the CSV, for programs.' },
  { id: 'xlsx', label: 'XLSX (an Excel workbook)', hint: 'The same columns as the CSV, in a workbook for Excel, LibreOffice or Numbers. No message text.' },
  { id: 'maildir-zip', label: 'Maildir folders in a ZIP', hint: 'Your folders, each message byte for byte with its flags in the file name (read, flagged, replied). For importing into a mail server or program that reads Maildir.' },
  { id: 'attachments-zip', label: 'Attachments in a ZIP', hint: 'Every attachment, each distinct file once, and an _index.csv that says which messages carried it. Files over 20 MB are left out and listed.' },
  { id: 'pdf', label: 'PDF (the text, with contents)', hint: 'The messages as text, with a cover page, a table of contents, bookmarks and page numbers. It is not a picture of the original: images and layout are left out. Up to 500 messages.' },
]

/** The layouts of the attachments zip, as the dialog describes them. */
export const ATTACHMENT_LAYOUTS: { id: AttachmentLayout; label: string; hint: string }[] = [
  { id: 'flat', label: 'All files together', hint: 'Every file at the top of the zip.' },
  { id: 'by-message', label: 'A folder for each message', hint: 'Each file goes in the folder of the first message that carried it; the index lists the others.' },
]

export const exportDownloadUrl = (id: number): string => `/api/v1/exports/${id}/download`

/**
 * The exports of the sidebar (docs/spec/09): a selection written to a file by a job. Progress is read again every second or two
 * while any export is queued or running, and not otherwise.
 */
export function useExports(client: Api = defaultApi, every = 1500) {
  const exports = ref<Export[]>([])
  const error = ref<Problem | null>(null)
  let timer = 0
  let stopped = false

  const active = () => exports.value.some((x) => x.state === 'queued' || x.state === 'running')

  async function call<T>(fn: () => Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T | true | null> {
    error.value = null
    try {
      const res = await fn()
      if (!res.error && res.response.ok) return res.data ?? true
      error.value = problemOf(res.error, res.response)
      return null
    } catch {
      error.value = { slug: 'network', status: 0, detail: '' }
      return null
    }
  }

  function schedule() {
    window.clearTimeout(timer)
    if (stopped || !active()) return
    timer = window.setTimeout(() => void load(), every)
  }

  /** Reads the exports again; keeps reading while one is still being written. */
  async function load(): Promise<void> {
    const res = await call<{ exports: Export[] }>(() => client.GET('/exports'))
    if (res && res !== true) exports.value = res.exports
    schedule()
  }

  /** Starts an export. Resolves to it, or null with the reason in `error`. */
  async function create(selection: components['schemas']['BulkSelection'], format: ExportFormat, options?: ExportOptions): Promise<Export | null> {
    const made = await call<Export>(() => client.POST('/exports', { body: options ? { selection, format, options } : { selection, format } }))
    if (made && made !== true) {
      await load()
      return made
    }
    return null
  }

  async function remove(id: number): Promise<void> {
    await call(() => client.DELETE('/exports/{id}', { params: { path: { id } } }))
    await load()
  }

  function clearError() {
    error.value = null
  }

  onBeforeUnmount(() => {
    stopped = true
    window.clearTimeout(timer)
  })

  return { exports, error, load, create, remove, clearError }
}
