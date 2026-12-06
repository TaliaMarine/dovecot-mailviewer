import { createVuetify } from 'vuetify'
import { aliases, mdi } from 'vuetify/iconsets/mdi-svg'
import { tokens, vuetifyColors, themeCss, type ThemeName } from './tokens'

function initialTheme(): ThemeName {
  let mode = 'system'
  try {
    mode = JSON.parse(localStorage.getItem('frk.theme') ?? '"system"') as string
  } catch {
    // storage unavailable or corrupt: follow the OS
  }
  const dark = mode === 'system' ? window.matchMedia('(prefers-color-scheme: dark)').matches : mode === 'dark'
  return dark ? 'sortingDark' : 'sortingLight'
}

/** Install the design tokens as CSS variables, once, before first paint. */
export function installThemeCss(): void {
  const style = document.createElement('style')
  style.id = 'frk-tokens'
  style.textContent = themeCss()
  document.head.prepend(style)
  document.documentElement.dataset.theme = initialTheme()
}

export function createFrkVuetify() {
  return createVuetify({
    icons: { defaultSet: 'mdi', aliases, sets: { mdi } },
    theme: {
      defaultTheme: initialTheme(),
      themes: {
        sortingLight: { dark: false, colors: vuetifyColors(tokens.sortingLight) },
        sortingDark: { dark: true, colors: vuetifyColors(tokens.sortingDark) },
      },
    },
    // Component tweaks go through defaults, never !important (12 §2).
    defaults: {
      VBtn: { variant: 'text', rounded: 'md', density: 'comfortable' },
      VChip: { variant: 'tonal', size: 'small', rounded: 'md' },
      VList: { density: 'compact' },
      VCard: { flat: true, border: true },
      VTooltip: { location: 'bottom', openDelay: 400 },
    },
  })
}
