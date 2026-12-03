export type Theme = 'system' | 'light' | 'dark'
const key = 'xinghe-theme-mode'
const legacyKey = 'xinghe.theme'

export function savedTheme(): Theme {
  const value = localStorage.getItem(key) ?? localStorage.getItem(legacyKey)
  return value === 'light' || value === 'dark' ? value : 'system'
}

export function resolveTheme(theme: Theme): 'light' | 'dark' {
  if (theme === 'light' || theme === 'dark') return theme
  return typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark'
}

export function setTheme(theme: Theme) {
  const root = document.documentElement
  root.dataset.themeMode = theme
  root.dataset.theme = resolveTheme(theme)
  localStorage.setItem(key, theme)
}

export function nextTheme(theme: Theme): Theme {
  return theme === 'system' ? 'dark' : theme === 'dark' ? 'light' : 'system'
}

export function themeLabel(theme: Theme): string {
  return theme === 'dark' ? '深色' : theme === 'light' ? '浅色' : '跟随系统'
}

export function themeGlyph(theme: Theme): string {
  return theme === 'dark' ? '☾' : theme === 'light' ? '☀' : '◐'
}
