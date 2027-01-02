// The PDF preview host (docs/spec/15 §6.3) is a few static files that the app serves under /pdf-host/: its own page and
// script (web/pdf-host/) and the files of pdf.js that it needs, copied out of node_modules. They are not part of the app's
// bundle: the app never loads pdf.js, only the sandboxed frame does. In development this plugin serves them; in a build it
// writes them into the output, with the same content types and headers as the Go server gives them in production
// (internal/webui), so what the browser meets is the same.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { extname, join } from 'node:path'
import type { Plugin } from 'vite'

/**
 * The policy of the host's page. It is the strictest that lets pdf.js work, and internal/webui/webui.go carries the same text
 * (web/src/preview/pdfHostHeaders.test.ts keeps the two equal):
 *  - script-src 'self' 'wasm-unsafe-eval': the host's script and pdf.js, and WebAssembly (JPEG 2000, JBIG2, colour profiles);
 *    never inline script and never eval (pdf.js is also told isEvalSupported:false).
 *  - worker-src blob: 'self': pdf.js starts its worker from a blob that imports the worker file.
 *  - connect-src 'self': the worker reads fonts, cmaps and wasm from this server. An opaque-origin frame sends no cookies, and
 *    without an ACAO header nothing of the app's API can be read, so this reaches nothing but these static files.
 *  - img-src and font-src blob: data:, style-src 'self' 'unsafe-inline': pictures and fonts that pdf.js makes from the PDF.
 *  - frame-ancestors 'self': only the app itself may frame it. Not base-uri, not form-action: there are no forms and no <base>.
 */
export const PDF_HOST_CSP =
  "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; worker-src blob: 'self'; style-src 'self' 'unsafe-inline'; " +
  "img-src blob: data:; font-src blob: data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"

const PREFIX = '/pdf-host/'

const TYPES: Record<string, string> = {
  '.html': 'text/html; charset=utf-8', '.mjs': 'text/javascript; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.css': 'text/css; charset=utf-8',
  '.wasm': 'application/wasm', '.bcmap': 'application/octet-stream', '.pfb': 'application/octet-stream', '.ttf': 'font/ttf', '.icc': 'application/octet-stream',
  '.txt': 'text/plain; charset=utf-8',
}

/** Files of pdfjs-dist that the host needs, as [source relative to the package, published path under /pdf-host/vendor/]. */
function vendorFiles(pkg: string): [string, string][] {
  const out: [string, string][] = [['build/pdf.min.mjs', 'pdf.min.mjs'], ['build/pdf.worker.min.mjs', 'pdf.worker.min.mjs'], ['LICENSE', 'LICENSE-pdfjs.txt']]
  // Data that pdf.js reads when a PDF needs it. The scripting sandbox (quickjs) is left out: scripting is off and stays off.
  for (const dir of ['cmaps', 'standard_fonts', 'wasm', 'iccs']) {
    const base = join(pkg, dir)
    if (!existsSync(base)) continue
    for (const f of readdirSync(base)) {
      if (/quickjs/i.test(f) || statSync(join(base, f)).isDirectory()) continue
      // The licence texts of the fonts and codecs travel with them, as text files.
      out.push([`${dir}/${f}`, `${dir}/${/^LICENSE/.test(f) ? `${f}.txt` : f}`])
    }
  }
  return out
}

/**
 * pdf.js' worker as a classic script. An opaque-origin frame cannot start a module worker (the browser refuses it, measured
 * in Chromium), but it can start a classic one from a blob. The worker file is an ES module only by its last statement and by
 * `import.meta.url` in the WebAssembly glue, so both are rewritten here. The build fails, rather than ships something
 * unknown, when an upgrade of pdfjs-dist changes that shape, so that it is noticed and not silently slower. (Should the
 * worker fail to start in a browser, the host falls back to pdf.js' own worker on the main thread.)
 */
export function classicWorker(source: string): string {
  const tail = 'export{WorkerMessageHandler};'
  const body = source.trimEnd()
  if (!body.endsWith(tail)) throw new Error('pdf.worker.min.mjs no longer ends with export{WorkerMessageHandler}; update classicWorker')
  const out = body.slice(0, -tail.length).replaceAll('import.meta.url', 'self.location.href')
  if (out.includes('import.meta') || !out.endsWith('globalThis.pdfjsWorker={WorkerMessageHandler};') || /^\s*import[\s{*"']/.test(out)) {
    throw new Error('pdf.worker.min.mjs still has module syntax after classicWorker; update it')
  }
  return `${out}\n`
}

function ownFiles(dir: string): [string, string][] {
  return readdirSync(dir)
    .filter((f) => /\.(html|css|mjs)$/.test(f))
    .map((f) => [join(dir, f), f])
}

export function pdfHost(root: string): Plugin {
  const pkg = join(root, 'node_modules', 'pdfjs-dist')
  const own = join(root, 'pdf-host')
  /** Published path (below /pdf-host/) to its content. */
  const table = () => {
    const m = new Map<string, () => Buffer>()
    for (const [abs, name] of ownFiles(own)) m.set(name, () => readFileSync(abs))
    for (const [src, name] of vendorFiles(pkg)) m.set(`vendor/${name}`, () => readFileSync(join(pkg, src)))
    m.set('vendor/pdf.worker.classic.js', () => Buffer.from(classicWorker(readFileSync(join(pkg, 'build/pdf.worker.min.mjs'), 'utf8'))))
    return m
  }

  const handler = (req: { url?: string; method?: string }, res: import('node:http').ServerResponse, next: () => void) => {
    const url = (req.url ?? '').split('?')[0] ?? ''
    if (!url.startsWith(PREFIX)) return next()
    const rel = decodeURIComponent(url.slice(PREFIX.length))
    const content = table().get(rel)
    if (!content) {
      res.statusCode = 404
      res.end('not found')
      return
    }
    res.setHeader('Content-Type', TYPES[extname(rel)] ?? 'application/octet-stream')
    res.setHeader('Access-Control-Allow-Origin', '*')
    res.setHeader('Cache-Control', 'no-cache')
    res.setHeader('X-Content-Type-Options', 'nosniff')
    if (rel === 'index.html') {
      res.setHeader('Content-Security-Policy', PDF_HOST_CSP)
      res.setHeader('X-Frame-Options', 'SAMEORIGIN')
    }
    res.end(content())
  }

  return {
    name: 'frk-pdf-host',
    configureServer: (server) => void server.middlewares.use(handler),
    configurePreviewServer: (server) => void server.middlewares.use(handler),
    generateBundle() {
      for (const [rel, content] of table()) {
        this.emitFile({ type: 'asset', fileName: `pdf-host/${rel}`, source: content() })
      }
    },
  }
}
