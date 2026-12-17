import { useSyncExternalStore } from 'react'
import { syncFavicon } from './favicon'

export type ThemeMode = 'light' | 'dark' | 'system'
const KEY = 'pgm-theme'
const listeners = new Set<() => void>()

function read(): ThemeMode {
  const v = localStorage.getItem(KEY)
  return v === 'light' || v === 'dark' ? v : 'system'
}

function apply(mode: ThemeMode) {
  const dark = mode === 'dark' || (mode === 'system' && matchMedia('(prefers-color-scheme: dark)').matches)
  document.documentElement.classList.toggle('dark', dark)
  syncFavicon()
}

let current: ThemeMode = typeof localStorage === 'undefined' ? 'system' : read()

export function initTheme() {
  apply(current)
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => current === 'system' && apply('system'))
  // 首帧之后才开启颜色过渡,避免加载时闪动
  requestAnimationFrame(() => document.documentElement.classList.add('theme-ready'))
}

export function setTheme(mode: ThemeMode) {
  current = mode
  if (mode === 'system') localStorage.removeItem(KEY)
  else localStorage.setItem(KEY, mode)
  apply(mode)
  listeners.forEach((l) => l())
}

export function useTheme(): ThemeMode {
  return useSyncExternalStore(
    (cb) => {
      listeners.add(cb)
      return () => listeners.delete(cb)
    },
    () => current,
  )
}

// ───── 主题色 ─────
export const ACCENTS = [
  { id: 'blue', label: '蓝色', swatch: 'oklch(0.57 0.2 258)' },
  { id: 'violet', label: '紫色', swatch: 'oklch(0.585 0.2 285)' },
  { id: 'teal', label: '青色', swatch: 'oklch(0.6 0.12 195)' },
  { id: 'emerald', label: '绿色', swatch: 'oklch(0.6 0.15 155)' },
  { id: 'rose', label: '玫红', swatch: 'oklch(0.6 0.21 10)' },
  { id: 'orange', label: '橙色', swatch: 'oklch(0.67 0.18 50)' },
] as const
export type AccentId = (typeof ACCENTS)[number]['id']

const ACCENT_KEY = 'pgm-accent'
const accentListeners = new Set<() => void>()

function readAccent(): AccentId {
  const v = typeof localStorage === 'undefined' ? null : localStorage.getItem(ACCENT_KEY)
  return ACCENTS.some((a) => a.id === v) ? (v as AccentId) : 'blue'
}
let currentAccent: AccentId = readAccent()

function applyAccent(id: AccentId) {
  if (id === 'blue') document.documentElement.removeAttribute('data-accent')
  else document.documentElement.setAttribute('data-accent', id)
  syncFavicon()
}

export function initAccent() {
  applyAccent(currentAccent)
}

export function setAccent(id: AccentId) {
  currentAccent = id
  if (id === 'blue') localStorage.removeItem(ACCENT_KEY)
  else localStorage.setItem(ACCENT_KEY, id)
  applyAccent(id)
  accentListeners.forEach((l) => l())
}

export function useAccent(): AccentId {
  return useSyncExternalStore(
    (cb) => {
      accentListeners.add(cb)
      return () => accentListeners.delete(cb)
    },
    () => currentAccent,
  )
}
