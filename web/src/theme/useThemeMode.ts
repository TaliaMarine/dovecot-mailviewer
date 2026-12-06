import { computed, watchEffect } from 'vue'
import { usePreferredDark, useStorage } from '@vueuse/core'
import { useTheme } from 'vuetify'
import type { ThemeName } from './tokens'

export type ThemeMode = 'system' | 'light' | 'dark'

/**
 * Light, dark, or follow the OS. Vuetify's own `system` mode only resolves to themes literally
 * named `light` and `dark`, so we resolve it here and always hand Vuetify an explicit name.
 */
export function useThemeMode() {
  const vuetify = useTheme()
  const mode = useStorage<ThemeMode>('frk.theme', 'system')
  const prefersDark = usePreferredDark()
  const name = computed<ThemeName>(() => {
    const dark = mode.value === 'system' ? prefersDark.value : mode.value === 'dark'
    return dark ? 'sortingDark' : 'sortingLight'
  })
  watchEffect(() => {
    void vuetify.change(name.value)
    document.documentElement.dataset.theme = name.value
  })
  const cycle = () => {
    mode.value = mode.value === 'system' ? 'light' : mode.value === 'light' ? 'dark' : 'system'
  }
  return { mode, name, cycle }
}
