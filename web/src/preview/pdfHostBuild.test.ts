import { describe, expect, it } from 'vitest'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { classicWorker, PDF_HOST_CSP } from '../../vite-plugins/pdfHost.ts'

const repo = join(__dirname, '../../..')

describe('the PDF host as it is built and served', () => {
  it('has the same policy in the dev server as the Go server sends in production', () => {
    const go = readFileSync(join(repo, 'internal/webui/webui.go'), 'utf8')
    const decl = /const PDFHostCSP = ((?:"[^"\n]*"\s*\+?\s*)+)/.exec(go)
    expect(decl, 'PDFHostCSP in internal/webui/webui.go').not.toBeNull()
    const text = [...decl![1]!.matchAll(/"([^"\n]*)"/g)].map((m) => m[1]).join('')
    expect(text).toBe(PDF_HOST_CSP)
  })

  it('never allows inline script, eval, remote sources or other origins to frame it', () => {
    const d = Object.fromEntries(PDF_HOST_CSP.split('; ').map((x) => [x.split(' ')[0], x.split(' ').slice(1).join(' ')]))
    expect(d['script-src']).toBe("'self' 'wasm-unsafe-eval'")
    expect(d['default-src']).toBe("'none'")
    expect(d['frame-ancestors']).toBe("'self'")
    expect(d['connect-src']).toBe("'self'")
    expect(PDF_HOST_CSP.replace("'wasm-unsafe-eval'", '')).not.toMatch(/unsafe-eval|https?:|\*|ws:/)
  })

  it('turns pdf.js’ module worker into a classic script, or fails loudly when an upgrade changes its shape', () => {
    const real = readFileSync(join(__dirname, '../../node_modules/pdfjs-dist/build/pdf.worker.min.mjs'), 'utf8')
    const classic = classicWorker(real)
    expect(classic).not.toMatch(/import\.meta/)
    expect(classic.trimEnd().endsWith('globalThis.pdfjsWorker={WorkerMessageHandler};')).toBe(true)
    expect(classic).not.toMatch(/export\{/)
    expect(classic).toContain('self.location.href')
    expect(() => classicWorker('var a=1;export{a};')).toThrow(/no longer ends with/)
    expect(() => classicWorker('import x from "y";globalThis.pdfjsWorker={WorkerMessageHandler};export{WorkerMessageHandler};')).toThrow(/module syntax/)
  })

  it('pins pdf.js to one exact version', () => {
    const pkg = JSON.parse(readFileSync(join(__dirname, '../../package.json'), 'utf8')) as { dependencies: Record<string, string> }
    expect(pkg.dependencies['pdfjs-dist']).toMatch(/^\d+\.\d+\.\d+$/)
  })
})
