export type Theme = 'system' | 'light' | 'dark'
const key = 'xinghe.theme'

export function savedTheme(): Theme {
  const value = localStorage.getItem(key)
  return value === 'light' || value === 'dark' ? value : 'system'
}

export function setTheme(theme: Theme) {
  const root = document.documentElement
  if (theme === 'system') delete root.dataset.theme
  else root.dataset.theme = theme
  localStorage.setItem(key, theme)
}
