import { describe, expect, it } from 'vitest'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { FRAME_SANDBOX } from '@/mail/frame'
import { PDF_HOST_SANDBOX, PDF_HOST_URL } from '@/preview/pdfHost'

// 12 §5.2 and decisions MAIL-7 / FB-A3. Two kinds of iframe exist in the app, each bound to one constant from one module:
//  - the message frame (FRAME_SANDBOX): same-origin so that the reader can measure it, and never allow-scripts;
//  - the PDF host (PDF_HOST_SANDBOX): allow-scripts and NEVER allow-same-origin, so that it has an opaque origin and nothing of
//    the app (cookies, storage, DOM) is within its reach.
// The dangerous pair is both together: a script that runs with the app's origin. These are build-time guards, not review habits.
const root = __dirname
const files: string[] = []
const walk = (dir: string) => {
  for (const e of readdirSync(dir)) {
    const p = join(dir, e)
    if (statSync(p).isDirectory()) walk(p)
    else if (/\.(vue|ts)$/.test(e) && !/\.test\.ts$/.test(e)) files.push(p)
  }
}
walk(root)

const isComment = (line: string) => /^\s*(\/\/|\/\*|\*|<!--)/.test(line)

describe('iframe sandboxes', () => {
  it('scans the sources', () => expect(files.length).toBeGreaterThan(5))

  it('the two constants have one invariant each', () => {
    expect(FRAME_SANDBOX).not.toContain('allow-scripts')
    expect(PDF_HOST_SANDBOX).toBe('allow-scripts')
    expect(PDF_HOST_SANDBOX).not.toContain('allow-same-origin')
    // And neither could be the other by accident.
    expect(FRAME_SANDBOX).not.toBe(PDF_HOST_SANDBOX)
  })

  it('no sandbox attribute is a literal: each is bound to one of the two constants', () => {
    const offenders = files
      .filter((f) => readFileSync(f, 'utf8').split('\n').some((l) => /(?<!:)\bsandbox\s*=\s*["'`]/.test(l) && !isComment(l)))
      .map((f) => relative(root, f))
    expect(offenders).toEqual([])
  })

  it('allow-scripts is written in one module only (comments aside)', () => {
    const offenders = files
      .filter((f) => readFileSync(f, 'utf8').split('\n').some((l) => /allow-scripts/.test(l) && !isComment(l)))
      .map((f) => relative(root, f))
    expect(offenders).toEqual(['preview/pdfHost.ts'])
  })

  it('every iframe in the app is the message frame or the PDF host, each bound to its constant', () => {
    const withIframe = files.filter((f) => f.endsWith('.vue') && /<iframe\b/.test(readFileSync(f, 'utf8')))
    expect(withIframe.length).toBeGreaterThanOrEqual(3) // the demo reader, the live reader and the PDF viewer
    const seen = { message: 0, host: 0 }
    for (const f of withIframe) {
      const tags = readFileSync(f, 'utf8').match(/<iframe\b[^>]*>|<iframe\b[^>]*\/>/gs) ?? []
      for (const tag of tags) {
        const where = relative(root, f)
        expect(tag, where).not.toMatch(/\ballow-(scripts|same-origin)\b/) // never spelled out in a template
        if (/:sandbox="PDF_HOST_SANDBOX"/.test(tag)) {
          seen.host++
          expect(tag, where).toMatch(/:src="PDF_HOST_URL"/) // the host's own page, nothing else
          expect(tag, where).toMatch(/referrerpolicy="no-referrer"/)
          expect(tag, where).not.toMatch(/\bsrcdoc\b|:srcdoc/) // a frame made of strings would not be the host
        } else {
          seen.message++
          expect(tag, where).toMatch(/:sandbox="FRAME_SANDBOX"/)
        }
      }
    }
    expect(seen.host).toBe(1)
    expect(seen.message).toBeGreaterThanOrEqual(2)
    expect(PDF_HOST_URL).toBe('/pdf-host/index.html')
  })

  it('the host page carries no script of its own: CSP forbids inline script, so none may be relied on', () => {
    const html = readFileSync(join(root, '../pdf-host/index.html'), 'utf8')
    expect(html).not.toMatch(/<script(?![^>]*\bsrc=)/i)
    expect(html).not.toMatch(/\son[a-z]+\s*=/i)
    expect(html).not.toMatch(/<iframe|<object|<embed|<form/i)
  })
})
