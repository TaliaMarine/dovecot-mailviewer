// The server's errors carry a stable `type` slug (about:blank#slug). The SPA words them (01 §5): what failed, and what to do.

export interface Problem {
  /** The slug, e.g. "mailbox-login-failed", or "unknown". */
  slug: string
  status: number
  /** The server's own text, which is safe to show (it never contains input or secrets). */
  detail: string
}

export function problemOf(error: unknown, response?: Response): Problem {
  const e = (error ?? {}) as { type?: unknown; status?: unknown; detail?: unknown }
  const type = typeof e.type === 'string' ? e.type : ''
  const slug = type.includes('#') ? type.slice(type.indexOf('#') + 1) : type === 'about:blank' ? 'validation' : 'unknown'
  const status = typeof e.status === 'number' ? e.status : (response?.status ?? 0)
  return { slug, status, detail: typeof e.detail === 'string' ? e.detail : '' }
}

const WORDING: Record<string, string> = {
  'mailbox-not-connected': 'Connect your mailbox to read your mail.',
  'mailbox-login-failed': 'Mailbox login failed. Re-enter your password.',
  'mailbox-unreachable': "Can't reach the mail server. Try again in a moment.",
  'mailbox-server-busy': 'The mail server is busy and declined the login. Try again in a moment.',
  'mailbox-different': 'This account is connected to a different mailbox. Disconnect it first.',
  'mailbox-in-use': 'This mailbox is already connected to another account.',
  'mailbox-not-found': 'That folder no longer exists on the server.',
  'message-not-found': 'That message is no longer on the server.',
  'mailbox-changed': 'This folder was renumbered on the server. Reload it.',
  'message-too-large': 'This message is too large to open here. You can download its source.',
  'image-link-invalid': 'This image link has expired. Reload the message.',
  'image-blocked': 'This image is not on a public web server, so it was not loaded.',
  'too-many-senders': 'The list of trusted senders is full. Remove some first.',
  'too-many-attempts': 'Too many attempts. Wait a few minutes, then try again.',
  network: "Can't reach the server. Check your connection and try again.",
  'rate-limited': 'Too many requests. Wait a moment and try again.',
  csrf: 'The request was not accepted. Reload the page and try again.',
  unauthenticated: 'Your session ended. Sign in again.',
  internal: 'Something went wrong on the server. Try again.',
}

/**
 * What to tell the person. A refused login carries the mail server's own words, as the spec asks (02 §3).
 * Anything unknown gets a plain fallback, never a raw status line.
 */
export function describe(p: Problem): string {
  if (p.slug === 'mailbox-login-refused') return p.detail || 'The mail server refused this login.'
  return WORDING[p.slug] ?? (p.status >= 500 ? WORDING.internal! : "That didn't work. Check what you entered and try again.")
}

/** Problems that mean the mailbox needs to be (re)connected rather than the request retried. */
export function needsConnect(p: Problem): 'not-connected' | 'failed' | null {
  if (p.slug === 'mailbox-not-connected') return 'not-connected'
  if (p.slug === 'mailbox-login-failed') return 'failed'
  return null
}
