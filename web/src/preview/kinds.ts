// What a file is, for showing it inline (docs/spec/15 §6). Neither the declared type nor the file name is trusted for anything
// that matters: a picture or a PDF is shown only when they agree (or one of them says nothing), and anything that disagrees, or
// could run, is a card with a download button. The browser still checks the bytes themselves (an image is decoded as an image,
// pdf.js refuses a file without %PDF).

export const MB = 1024 * 1024
/** Above these sizes the preview is a card with a download button, not a picture or a viewer. */
export const CAPS = { image: 15 * MB, pdf: 30 * MB, text: 2 * MB } as const
/** The most of a text file that is shown, and the most rows of a table. */
export const TEXT_SHOWN = 256 * 1024
export const TABLE_ROWS = 500
export const TABLE_COLUMNS = 50

export type PreviewKind = 'image' | 'pdf' | 'text' | 'table' | 'card'
/** Why a file is a card and not shown: what the card says about it. */
export type CardReason = 'svg' | 'html' | 'risky' | 'mismatch' | 'too-big' | 'empty' | 'office' | 'archive' | 'media' | 'other'
export interface Choice {
  kind: PreviewKind
  /** Set when the kind is 'card'. */
  reason?: CardReason
  /** For a table: the separator. */
  delimiter?: ',' | '\t'
  /** A short name for the type of file, for the card: "Word document", "Picture (PNG)". */
  label: string
  /** The extension the name declares, lower case, without the dot. */
  ext: string
}

const IMAGE_EXT = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp'])
const IMAGE_MIME = new Set(['image/png', 'image/jpeg', 'image/pjpeg', 'image/jpg', 'image/gif', 'image/webp', 'image/bmp', 'image/x-ms-bmp'])
const TABLE_EXT: Record<string, ',' | '\t'> = { csv: ',', tsv: '\t', tab: '\t' }
const TEXT_EXT = new Set([
  'txt', 'text', 'log', 'md', 'markdown', 'rst', 'json', 'jsonl', 'ndjson', 'xml', 'yaml', 'yml', 'toml', 'ini', 'cfg', 'conf', 'properties', 'env',
  'sql', 'ics', 'vcf', 'diff', 'patch', 'tex', 'srt',
  'js', 'mjs', 'cjs', 'ts', 'tsx', 'jsx', 'py', 'rb', 'go', 'rs', 'java', 'kt', 'c', 'h', 'cc', 'cpp', 'hpp', 'cs', 'php', 'sh', 'bash', 'zsh', 'ps1', 'bat', 'cmd', 'vbs', 'pl', 'lua', 'swift', 'r', 'css', 'scss',
])
const OFFICE_EXT = new Set(['doc', 'docx', 'dot', 'dotx', 'odt', 'rtf', 'xls', 'xlsx', 'ods', 'ppt', 'pptx', 'odp', 'pages', 'numbers', 'key'])
const MACRO_EXT = new Set(['docm', 'xlsm', 'pptm', 'dotm', 'xlam'])
const ARCHIVE_EXT = new Set(['zip', '7z', 'rar', 'tar', 'gz', 'tgz', 'bz2', 'xz'])
const MEDIA_EXT = new Set(['mp3', 'm4a', 'aac', 'ogg', 'wav', 'flac', 'mp4', 'mov', 'webm', 'mkv', 'avi'])
/** Programs and shortcuts: never shown, and the card says so. */
const RISKY_EXT = new Set(['exe', 'dll', 'msi', 'scr', 'lnk', 'com', 'jar', 'apk', 'app', 'dmg', 'pif', 'hta', 'wsf', 'vbe', 'jse', 'reg', 'iso', 'cpl', 'msc'])

const LABELS: Record<string, string> = {
  png: 'Picture (PNG)', jpg: 'Picture (JPEG)', jpeg: 'Picture (JPEG)', gif: 'Picture (GIF)', webp: 'Picture (WebP)', bmp: 'Picture (BMP)', svg: 'Picture (SVG)',
  pdf: 'PDF document', doc: 'Word document', docx: 'Word document', odt: 'Text document', rtf: 'Rich text document', xls: 'Excel spreadsheet', xlsx: 'Excel spreadsheet',
  ods: 'Spreadsheet', ppt: 'PowerPoint presentation', pptx: 'PowerPoint presentation', odp: 'Presentation', csv: 'Table (CSV)', tsv: 'Table (TSV)', zip: 'Zip archive',
  html: 'Web page', htm: 'Web page', txt: 'Plain text', json: 'JSON', xml: 'XML', md: 'Markdown', eml: 'Email message',
}

/** The extension of a file name, lower case; "" when there is none or it is not a plain one. */
export function extensionOf(filename: string): string {
  const dot = filename.lastIndexOf('.')
  if (dot < 0 || dot === filename.length - 1) return ''
  const ext = filename.slice(dot + 1).toLowerCase()
  return /^[a-z0-9]{1,8}$/.test(ext) ? ext : ''
}

/** The declared type without its parameters, lower case. */
export const baseMime = (mime: string): string => mime.split(';', 1)[0]!.trim().toLowerCase()

type Family = 'image' | 'pdf' | 'text' | 'table' | 'svg' | 'html' | 'office' | 'archive' | 'media' | 'risky' | 'generic' | 'unknown'

function familyOfMime(m: string): Family {
  if (m === '' || m === 'application/octet-stream' || m === 'binary/octet-stream' || m === 'application/unknown') return 'generic'
  if (m.includes('svg')) return 'svg'
  if (m === 'text/html' || m === 'application/xhtml+xml') return 'html'
  if (IMAGE_MIME.has(m)) return 'image'
  if (m === 'application/pdf' || m === 'application/x-pdf') return 'pdf'
  if (m === 'text/csv' || m === 'text/tab-separated-values') return 'table'
  if (m.startsWith('text/') || m === 'application/json' || m === 'application/xml' || m === 'application/x-ndjson' || m.endsWith('+json') || m.endsWith('+xml')) return 'text'
  if (m.startsWith('audio/') || m.startsWith('video/')) return 'media'
  if (m === 'application/zip' || m === 'application/x-zip-compressed' || m.includes('compressed') || m === 'application/gzip' || m === 'application/x-tar') return 'archive'
  if (m.includes('officedocument') || m.includes('opendocument') || m === 'application/msword' || m.includes('ms-excel') || m.includes('ms-powerpoint') || m === 'application/rtf') return 'office'
  if (m.includes('msdownload') || m.includes('x-msdos-program') || m.includes('x-executable') || m.includes('x-sh')) return 'risky'
  return 'unknown'
}

function familyOfExt(e: string): Family {
  if (e === '') return 'unknown'
  if (e === 'svg' || e === 'svgz') return 'svg'
  if (e === 'html' || e === 'htm' || e === 'xhtml') return 'html'
  if (IMAGE_EXT.has(e)) return 'image'
  if (e === 'pdf') return 'pdf'
  if (e in TABLE_EXT) return 'table'
  if (RISKY_EXT.has(e) || MACRO_EXT.has(e)) return 'risky'
  if (TEXT_EXT.has(e)) return 'text'
  if (OFFICE_EXT.has(e)) return 'office'
  if (ARCHIVE_EXT.has(e)) return 'archive'
  if (MEDIA_EXT.has(e)) return 'media'
  return 'unknown'
}

const SHOWN: readonly Family[] = ['image', 'pdf', 'text', 'table']

/** How to show this file. `size` is the size the mail says; the caps are applied to it. */
export function chooseKind(file: { mime: string; filename: string; size: number }): Choice {
  const ext = extensionOf(file.filename)
  const m = baseMime(file.mime)
  const fm = familyOfMime(m)
  const fe = familyOfExt(ext)
  const label = LABELS[ext] ?? (fm === 'pdf' ? LABELS.pdf! : fm === 'image' ? 'Picture' : ext ? `${ext.toUpperCase()} file` : 'File')
  const card = (reason: CardReason): Choice => ({ kind: 'card', reason, label, ext })

  // What could run, and what the app never draws, whatever the other side says.
  if (fm === 'svg' || fe === 'svg') return card('svg')
  if (fm === 'html' || fe === 'html') return card('html')
  if (fe === 'risky' || fm === 'risky') return card('risky')

  let family: Family
  if (fm === 'generic' || fm === 'unknown') family = fe
  else if (fe === 'unknown') family = fm
  else if (fm === fe || ((fm === 'text' || fm === 'table') && (fe === 'text' || fe === 'table'))) family = fe
  else if (SHOWN.includes(fm) || SHOWN.includes(fe)) return card('mismatch')
  else family = fe

  if (!SHOWN.includes(family)) return card(family === 'office' ? 'office' : family === 'archive' ? 'archive' : family === 'media' ? 'media' : 'other')
  if (file.size <= 0) return card('empty')
  const cap = family === 'image' ? CAPS.image : family === 'pdf' ? CAPS.pdf : CAPS.text
  if (file.size > cap) return card('too-big')
  if (family === 'table') return { kind: 'table', delimiter: ext === 'tsv' || ext === 'tab' || m === 'text/tab-separated-values' ? '\t' : TABLE_EXT[ext] ?? ',', label, ext }
  return { kind: family as 'image' | 'pdf' | 'text', label, ext }
}

/** What the card says when a file is not shown. */
export function cardText(c: Choice, size: number, cap?: number): string {
  switch (c.reason) {
    case 'svg': return 'SVG pictures are not shown here, because they can carry scripts. Download the file to open it yourself.'
    case 'html': return 'Web pages are not shown here. Download the file to open it yourself.'
    case 'risky': return 'This kind of file can run programs on a computer. It is never shown here. Download it only if you know what it is.'
    case 'mismatch': return 'The name of this file and its declared type do not agree, so it is not shown. Download it only if you know what it is.'
    case 'too-big': return `This file is ${size.toLocaleString('en')} bytes, too large to show here${cap ? ` (the limit is ${Math.round(cap / MB)} MB)` : ''}. Download it to open it.`
    case 'empty': return 'This file is empty.'
    case 'office': return 'Office documents are not drawn here. Their text is on the Text tab, and the file can be downloaded.'
    case 'archive': return 'Archives are not opened here. Download the file to open it.'
    case 'media': return 'Sound and video are not played here. Download the file to open it.'
    default: return 'This kind of file is not shown here. Its text, if it has any, is on the Text tab.'
  }
}

/** The cap that applies to a chosen kind, for the too-big card. */
export const capFor = (ext: string, mime: string): number => {
  const f = familyOfExt(ext) !== 'unknown' ? familyOfExt(ext) : familyOfMime(baseMime(mime))
  return f === 'image' ? CAPS.image : f === 'pdf' ? CAPS.pdf : CAPS.text
}
