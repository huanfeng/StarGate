import { describe, expect, it } from 'vitest'

// 项目规则:不使用浏览器自带的 confirm/alert/prompt,一律用应用内对话框(components/ui/confirm.tsx)。
const files = import.meta.glob('/src/**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }) as Record<string, string>

const WINDOW_CALL = /\bwindow\.(confirm|alert|prompt)\(/
const BARE_CALL = /(?<![.\w])(alert|prompt)\(/
const BARE_CONFIRM = /(?<![.\w])confirm\(/

describe('不使用浏览器原生对话框', () => {
  it('源码里没有原生 confirm/alert/prompt 调用', () => {
    const bad: string[] = []
    for (const [path, src] of Object.entries(files)) {
      if (/\.test\.(ts|tsx)$/.test(path)) continue
      const code = src
        .split('\n')
        .map((l) => l.replace(/\/\/.*$/, ''))
        .join('\n')
      if (WINDOW_CALL.test(code) || BARE_CALL.test(code) || (BARE_CONFIRM.test(code) && !path.endsWith('/shared/ui/confirm.tsx'))) bad.push(path)
    }
    expect(bad).toEqual([])
  })

  it('扫描确实读到了源码', () => {
    expect(Object.keys(files).length).toBeGreaterThan(20)
  })
})
