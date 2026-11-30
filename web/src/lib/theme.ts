export type Theme = 'system' | 'light' | 'dark'
export function savedTheme(): Theme { const v = localStorage.getItem('xinghe.theme'); return v === 'light' || v === 'dark' ? v : 'system' }
export function setTheme(theme: Theme) { document.documentElement.dataset.theme = theme; localStorage.setItem('xinghe.theme', theme) }
