// "Sorting room" design tokens (12 §1.1). This is the only place raw hex
// values may appear: components use CSS variables or Vuetify theme colours.

export type ThemeName = 'sortingLight' | 'sortingDark'

export interface Tokens {
  dark: boolean
  /** app background */
  paper: string
  /** second neutral: rails, facet panel, list header */
  frame: string
  /** text */
  ink: string
  /** the one accent: actions, selection, focus, links */
  registered: string
  /** unread marker, destructive actions, errors. Never decorative */
  franked: string
  /** awaiting a human decision: AI suggestions, staged actions, partial-index notices */
  pending: string
  /** text drawn on top of `registered` and `franked` fills */
  onAccent: string
}

export const tokens: Record<ThemeName, Tokens> = {
  sortingLight: {
    dark: false,
    paper: '#F3F5F7',
    frame: '#E6EAEE',
    ink: '#1E2632',
    registered: '#2449B8',
    franked: '#BE2F2A',
    pending: '#9E6210',
    onAccent: '#FFFFFF',
  },
  sortingDark: {
    dark: true,
    paper: '#14181F',
    frame: '#1C222B',
    ink: '#E4E8EE',
    registered: '#86A2FF',
    franked: '#FF7A6E',
    pending: '#E7AB4E',
    onAccent: '#14181F',
  },
}

/** Ten-hue categorical set for bundles, categories and charts. A category keeps its hue everywhere. */
export const categorical: Record<ThemeName, readonly string[]> = {
  sortingLight: [
    '#2449B8', '#B3541E', '#1F7A5C', '#8A3FA0', '#8A6D00',
    '#0F7C93', '#C23A6B', '#5A6B7B', '#587A1A', '#7A4B2A',
  ],
  sortingDark: [
    '#86A2FF', '#F09A5F', '#58C4A0', '#D49BE6', '#D9B93E',
    '#5CC6DE', '#F27BA3', '#A5B3C2', '#A9CF5A', '#C99772',
  ],
}

// ---- colour maths (WCAG 2.x relative luminance) -------------------------------------------

function channel(c: number): number {
  const s = c / 255
  return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
}

export function rgb(hex: string): [number, number, number] {
  const h = hex.replace('#', '')
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)) as [number, number, number]
}

export function hex(r: number, g: number, b: number): string {
  return '#' + [r, g, b].map((v) => Math.round(v).toString(16).padStart(2, '0')).join('').toUpperCase()
}

/** Mix `fg` over `bg` at `alpha` (0..1). Used to derive tints of ink instead of plain greys. */
export function mix(fg: string, bg: string, alpha: number): string {
  const f = rgb(fg)
  const b = rgb(bg)
  return hex(f[0] * alpha + b[0] * (1 - alpha), f[1] * alpha + b[1] * (1 - alpha), f[2] * alpha + b[2] * (1 - alpha))
}

export function luminance(color: string): number {
  const [r, g, b] = rgb(color)
  return 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
}

export function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number]
  return (hi + 0.05) / (lo + 0.05)
}

/** Secondary text: a tint of ink over the surface it sits on, never plain grey. */
export function inkMuted(t: Tokens, surface: string = t.paper): string {
  return mix(t.ink, surface, 0.74)
}

/** Everything the CSS needs, derived from the anchors. */
export function cssVariables(t: Tokens): Record<string, string> {
  // The ten hues, by slot: a tag keeps its hue in both themes (--frk-hue-1 to --frk-hue-10).
  const hues = Object.fromEntries(categorical[t.dark ? 'sortingDark' : 'sortingLight'].map((c, i) => [`--frk-hue-${i + 1}`, c]))
  return {
    ...hues,
    '--frk-paper': t.paper,
    '--frk-frame': t.frame,
    '--frk-ink': t.ink,
    '--frk-ink-muted': `color-mix(in srgb, ${t.ink} 74%, transparent)`,
    '--frk-hairline': `color-mix(in srgb, ${t.ink} 12%, transparent)`,
    '--frk-registered': t.registered,
    '--frk-franked': t.franked,
    '--frk-pending': t.pending,
    '--frk-on-accent': t.onAccent,
    '--frk-select': `color-mix(in srgb, ${t.registered} 12%, transparent)`,
    '--frk-hover': `color-mix(in srgb, ${t.ink} 5%, transparent)`,
  }
}

/** Colours handed to Vuetify so its components follow the same tokens. */
export function vuetifyColors(t: Tokens): Record<string, string> {
  return {
    background: t.paper,
    surface: t.paper,
    'surface-bright': t.paper,
    'surface-light': t.frame,
    'surface-variant': t.frame,
    'on-surface-variant': t.ink,
    primary: t.registered,
    'on-primary': t.onAccent,
    error: t.franked,
    'on-error': t.onAccent,
    warning: t.pending,
    'on-warning': t.onAccent,
    'on-background': t.ink,
    'on-surface': t.ink,
    info: t.registered,
    success: t.registered,
  }
}

/** CSS text for both themes, keyed on `data-theme` on <html> (set by useThemeMode). */
export function themeCss(): string {
  const block = (name: ThemeName) =>
    `:root[data-theme="${name}"]{color-scheme:${tokens[name].dark ? 'dark' : 'light'};${Object.entries(cssVariables(tokens[name]))
      .map(([k, v]) => `${k}:${v}`)
      .join(';')}}`
  return [block('sortingLight'), block('sortingDark')].join('\n')
}
