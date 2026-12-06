import { describe, expect, it } from 'vitest'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'

// 12 §5.2: the reader iframe must never get allow-scripts. With allow-same-origin it would let
// a message escape the sandbox, so this is a build-time guard rather than a review habit.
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

describe('email rendering safety', () => {
  it('scans the sources', () => expect(files.length).toBeGreaterThan(5))

  it('no sandbox attribute anywhere grants allow-scripts', () => {
    const offenders = files.filter((f) => /sandbox\s*=\s*["'`][^"'`]*allow-scripts/.test(readFileSync(f, 'utf8'))).map((f) => relative(root, f))
    expect(offenders).toEqual([])
  })

  it('every iframe in the app is the sandboxed message frame, bound to the one shared constant', () => {
    const withIframe = files.filter((f) => f.endsWith('.vue') && /<iframe\b/.test(readFileSync(f, 'utf8')))
    expect(withIframe.length).toBeGreaterThanOrEqual(2) // the demo reader and the live reader
    for (const f of withIframe) {
      const src = readFileSync(f, 'utf8')
      const tags = src.match(/<iframe\b[^>]*>/gs) ?? []
      for (const tag of tags) {
        expect(tag, relative(root, f)).toMatch(/:sandbox="FRAME_SANDBOX"/)
        expect(tag, relative(root, f)).not.toMatch(/\ballow-scripts\b/)
      }
    }
  })
})
