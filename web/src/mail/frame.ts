// Everything that decides how a message body is allowed to behave in the browser lives here, so the demo reader and
// the live reader cannot drift apart (12 §5). The body is shown in an iframe that is same-origin (so the parent can
// measure it and see which link was hovered) but has NO allow-scripts, and whose document carries a CSP that
// forbids scripts and any loading beyond inline data. A test fails the build if either guard is weakened.
import DOMPurify from 'dompurify'
import { tokens } from '@/theme/tokens'

/** The sandbox attribute of the message frame. It must never contain allow-scripts. */
export const FRAME_SANDBOX = 'allow-same-origin allow-popups allow-popups-to-escape-sandbox'

/** Where the server fetches remote images for the reader (so the sender never sees the reader). */
export const IMAGE_PROXY_PATH = '/api/v1/proxy/image'

/**
 * The CSP inside the message document: no scripts, no network, only inline images and styles. When the person has
 * allowed remote images, the one extra place an image may come from is the image proxy on this same origin, by
 * exact path. The sender's own servers are never allowed.
 */
export function frameCsp(imageProxyOrigin?: string): string {
  // Only a plain origin may go into the policy: anything else could add sources or directives.
  const proxy = imageProxyOrigin && /^https?:\/\/[A-Za-z0-9.:[\]-]+$/.test(imageProxyOrigin) ? ` ${imageProxyOrigin}${IMAGE_PROXY_PATH}` : ''
  return `default-src 'none'; script-src 'none'; img-src data:${proxy}; style-src 'unsafe-inline'; font-src data:`
}

/** The policy when nothing remote may load. */
export const FRAME_CSP = frameCsp()

/**
 * The browser's own pass over HTML that the server already sanitised (defence in depth: the server sanitiser is the
 * first line, this is the second, and the CSP and the sandbox are the third and fourth).
 */
export function cleanForFrame(html: string): string {
  return DOMPurify.sanitize(html, {
    USE_PROFILES: { html: true },
    FORBID_TAGS: ['style', 'form', 'input', 'button', 'iframe', 'object', 'embed', 'meta', 'link', 'base'],
    FORBID_ATTR: ['srcset', 'background', 'formaction', 'ping'],
  })
}

// Email bodies are written for light backgrounds, so the document is always light. Dark mode for bodies is opt-in
// later (12 §5.6). The colours come from the tokens, not from literals.
const doc = tokens.sortingLight

/** The complete document for the iframe's srcdoc. `body` must already be clean. */
export function frameDocument(body: string, opts: { showDemoRemoteImages?: boolean; imageProxyOrigin?: string } = {}): string {
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="${frameCsp(opts.imageProxyOrigin)}"><base target="_blank"><style>
:root{color-scheme:light}
body{margin:0;padding:4px 2px 24px;background:${doc.onAccent};color:${doc.ink};font:16px/1.55 'Atkinson Hyperlegible Next Variable',system-ui,sans-serif;max-width:72ch;overflow-wrap:anywhere}
a{color:${doc.registered}}
blockquote{margin:12px 0;padding-left:12px;border-left:2px solid ${doc.frame};color:${doc.ink}}
blockquote blockquote{margin-left:0}
table{border-collapse:collapse;margin:12px 0}
th,td{padding:4px 12px 4px 0;text-align:left;vertical-align:top}
thead th{border-bottom:1px solid ${doc.frame}}
h2{font-size:19px;margin:0 0 8px}
img{max-width:100%;height:auto}
img[data-frk-blocked]{display:inline-block;min-width:24px;min-height:18px;padding:2px 6px;background:${doc.frame};color:${doc.ink};font-size:13px;border:1px dashed ${doc.ink};box-sizing:border-box}
img[data-frk-blocked]::before{content:'Image blocked'}
[data-remote-image]{display:${opts.showDemoRemoteImages ? 'block' : 'none'};margin:8px 0;padding:24px;background:${doc.frame};text-align:center}
</style></head><body>${body}</body></html>`
}

/** Splits a URL into the host to emphasise and the rest, for the link chip. */
export function hostOf(url: string): { host: string; rest: string } {
  try {
    const u = new URL(url)
    return { host: u.host || u.protocol, rest: u.pathname + u.search }
  } catch {
    return { host: url, rest: '' }
  }
}

/** Opens a link from a message safely: web links in a new tab with no opener and no referrer, mail links in the mail client. */
export function openLink(href: string): void {
  let u: URL
  try {
    u = new URL(href)
  } catch {
    return
  }
  if (u.protocol === 'http:' || u.protocol === 'https:') window.open(u.href, '_blank', 'noopener,noreferrer')
  else if (u.protocol === 'mailto:') window.location.href = u.href
}
