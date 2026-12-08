/** A stretch of text, and whether it is one of the words searched for. */
export interface TextPart {
  text: string
  match?: boolean
}

/**
 * What the message list needs of a row. The prototype's sample messages and the live mail rows both satisfy it, so
 * one virtualised list serves both.
 */
export interface ListRow {
  id: number | string
  fromName: string
  subject: string
  snippet: string
  /** The subject and the snippet cut at the words searched for, when a search found some in them. */
  subjectParts?: readonly TextPart[]
  snippetParts?: readonly TextPart[]
  /** epoch milliseconds */
  date: number
  /** true if there is an attachment; the sample messages carry an `attachments` array instead */
  hasAttachments?: boolean
  attachments?: readonly unknown[]
}

/** What a parent can call on the message list (`InstanceType` does not work on generic components). */
export interface ListHandle {
  scrollToIndex(index: number, align?: 'start' | 'nearest'): void
  focus(): void
}
