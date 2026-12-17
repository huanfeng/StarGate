import { describe, expect, it } from 'vitest'

// 项目规则:悬停提示统一用 components/ui/tooltip.tsx(Tooltip / TruncateText / Button 的 tooltip 属性),
// 不用浏览器原生的 title 提示。这里扫描源码里的 JSX,发现原生元素(及会把 title 透传到 DOM 的组件)上写了 title 就失败。
const files = import.meta.glob('/src/**/*.tsx', { query: '?raw', import: 'default', eager: true }) as Record<string, string>

/** title 有其他用途、允许保留的原生元素:iframe 的 title 是给读屏软件的框架名称。 */
const ALLOWED_INTRINSIC = new Set(['iframe'])
/** 会把 title 透传到 DOM、从而变成原生提示的自有组件 */
const PASS_THROUGH = new Set(['Button', 'Badge', 'Input', 'Link', 'NavLink'])

/** 跳过字符串/模板字符串,返回结束位置之后的下标 */
function skipString(src: string, i: number): number {
  const q = src[i]
  i++
  while (i < src.length && src[i] !== q) {
    if (src[i] === '\\') i++
    else if (q === '`' && src[i] === '$' && src[i + 1] === '{') i = skipBraces(src, i + 1)
    i++
  }
  return i + 1
}

/** 从 '{' 开始跳过一段配对的花括号表达式,返回 '}' 的下标 */
function skipBraces(src: string, i: number): number {
  let depth = 0
  for (; i < src.length; i++) {
    const c = src[i]
    if (c === '"' || c === "'" || c === '`') {
      i = skipString(src, i) - 1
      continue
    }
    if (c === '{') depth++
    else if (c === '}' && --depth === 0) return i
  }
  return i
}

/** 找出源码里所有 JSX 开标签及其属性名:[{ tag, attrs, line }] */
export function jsxTags(src: string) {
  const code = src.replace(/\/\*[\s\S]*?\*\//g, (m) => m.replace(/[^\n]/g, ' ')).replace(/(^|[^:])\/\/.*$/gm, (m, p) => p + ' '.repeat(m.length - p.length))
  const out: { tag: string; attrs: string[]; line: number }[] = []
  const re = /<([A-Za-z][\w.]*)/g
  let m: RegExpExecArray | null
  while ((m = re.exec(code))) {
    // 前一个非空白字符是标识符/右括号时,这是泛型或比较运算(如 useState<T>、a < b),不是 JSX
    const before = code.slice(0, m.index).trimEnd()
    if (/[\w)\]]$/.test(before) && !/\breturn$/.test(before)) continue
    const tag = m[1]!
    const attrs: string[] = []
    let i = m.index + m[0].length
    for (; i < code.length; i++) {
      const c = code[i]!
      if (c === '>' || (c === '/' && code[i + 1] === '>')) break
      if (c === '{') i = skipBraces(code, i)
      else if (c === '"' || c === "'") i = skipString(code, i) - 1
      else if (/[\w-]/.test(c) && /\s/.test(code[i - 1]!)) {
        const name = /^[\w-]+/.exec(code.slice(i))![0]
        attrs.push(name)
        i += name.length - 1
      }
    }
    out.push({ tag, attrs, line: code.slice(0, m.index).split('\n').length })
  }
  return out
}

describe('悬停提示统一用 Tooltip,不用原生 title', () => {
  it('原生元素与透传组件上没有 title 属性', () => {
    const bad: string[] = []
    for (const [path, src] of Object.entries(files)) {
      if (/\.test\.tsx$/.test(path) || path.endsWith('/components/ui/tooltip.tsx')) continue
      const lucide = new Set(
        [...src.matchAll(/import\s*\{([^}]*)\}\s*from\s*'lucide-react'/g)].flatMap((m) =>
          m[1]!.split(',').map((s) =>
            s
              .trim()
              .split(/\s+as\s+/)
              .pop()!,
          ),
        ),
      )
      for (const t of jsxTags(src)) {
        if (!t.attrs.includes('title')) continue
        const intrinsic = /^[a-z]/.test(t.tag) && !ALLOWED_INTRINSIC.has(t.tag)
        if (intrinsic || t.tag.startsWith('motion.') || PASS_THROUGH.has(t.tag) || lucide.has(t.tag)) bad.push(`${path}:${t.line} <${t.tag} title>`)
      }
    }
    expect(bad).toEqual([])
  })

  it('扫描器能识别多行属性、表达式里的 > 与泛型', () => {
    const tags = jsxTags(`
      const a = useState<string | null>(null)
      const ok = x < y
      return (
        <div
          onClick={() => a > b}
          title={\`\${n}>\`}
        >
          <Button tooltip="x" aria-label="y" />
          <iframe title="预览" />
        </div>
      )`)
    expect(tags.map((t) => [t.tag, t.attrs])).toEqual([
      ['div', ['onClick', 'title']],
      ['Button', ['tooltip', 'aria-label']],
      ['iframe', ['title']],
    ])
  })

  it('扫描确实读到了源码', () => {
    expect(Object.keys(files).length).toBeGreaterThan(20)
  })
})
