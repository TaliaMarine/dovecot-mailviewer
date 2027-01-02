export const PROTOCOL: 'frk-pdf-host/1'
export const MAX_PAGES: number
export const MAX_PAGE_POINTS: number
export const MAX_CANVAS_PIXELS: number
export const MAX_LIVE_PAGES: number
export const MAX_IMAGE_PIXELS: number
export const MAX_FIND_PAGES: number
export const MAX_FIND_HITS: number
export const CSS_UNITS: number
export const MIN_ZOOM: number
export const MAX_ZOOM: number
export const GUTTER: number
export function clampZoom(z: number): number
export function fitWidthZoom(paneWidth: number, pageWidthPoints: number): number
export function canvasPlan(cssWidth: number, cssHeight: number, dpr: number): { tooBig: boolean; scale: number; capped?: boolean }
export function livePages(visible: number[], total: number): number[]
export function isColour(v: unknown): v is string
export type Command =
  | { type: 'load'; bytes: ArrayBuffer }
  | { type: 'goto'; page: number }
  | { type: 'zoom'; mode: 'fit' }
  | { type: 'zoom'; mode: 'scale'; zoom: number }
  | { type: 'find'; query: string; dir: 'first' | 'next' | 'prev' }
  | { type: 'theme'; paper: string; ink: string; frame: string }
export function parseCommand(data: unknown): Command | null
export function findHits(texts: string[], query: string, cap?: number): { page: number; nth: number }[]
export function reasonOf(err: unknown): 'password' | 'invalid' | 'empty' | 'aborted' | 'failed'
