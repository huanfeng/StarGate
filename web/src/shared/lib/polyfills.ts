/**
 * 旧浏览器补丁:构建只把语法降级到 Chrome 87 / Firefox 78 / Safari 14(见 vite.config.ts),
 * 不会补 API。这里补上代码(含依赖库)用到、而这些版本还没有的几个 API。
 * 例:Win7 上 Chrome 最高 109,没有 AbortSignal.any(116+),Web 下载会直接报错。
 * 只在缺失时定义,新浏览器不受影响。
 */

function define<T extends object>(target: T, name: string, value: unknown) {
  if (!(name in target)) Object.defineProperty(target, name, { value, configurable: true, writable: true })
}

export function installPolyfills() {
  // AbortSignal.any:Chrome 116 / Firefox 124 / Safari 17.4
  define(AbortSignal, 'any', function any(signals: AbortSignal[]): AbortSignal {
    const controller = new AbortController()
    for (const s of signals) {
      if (s.aborted) {
        controller.abort(s.reason)
        return controller.signal
      }
    }
    const onAbort = (e: Event) => {
      controller.abort((e.target as AbortSignal).reason)
      for (const s of signals) s.removeEventListener('abort', onAbort)
    }
    for (const s of signals) s.addEventListener('abort', onAbort)
    return controller.signal
  })

  // Object.hasOwn:Chrome 93(markdown 渲染库在用)
  define(Object, 'hasOwn', (obj: object, key: PropertyKey) => Object.prototype.hasOwnProperty.call(obj, key))

  // Array.prototype.at:Chrome 92;findLast / findLastIndex:Chrome 97
  define(Array.prototype, 'at', function at<T>(this: T[], i: number) {
    const n = Math.trunc(i) || 0
    return this[n < 0 ? this.length + n : n]
  })
  define(Array.prototype, 'findLastIndex', function findLastIndex<T>(this: T[], fn: (v: T, i: number, a: T[]) => unknown) {
    for (let i = this.length - 1; i >= 0; i--) if (fn(this[i]!, i, this)) return i
    return -1
  })
  define(Array.prototype, 'findLast', function findLast<T>(this: T[], fn: (v: T, i: number, a: T[]) => unknown) {
    for (let i = this.length - 1; i >= 0; i--) if (fn(this[i]!, i, this)) return this[i]
    return undefined
  })

  // crypto.randomUUID:Chrome 92,且只在 HTTPS 下可用;getRandomValues 处处可用
  if (typeof crypto !== 'undefined' && crypto.getRandomValues) {
    define(crypto, 'randomUUID', function randomUUID() {
      const b = crypto.getRandomValues(new Uint8Array(16))
      b[6] = (b[6]! & 0x0f) | 0x40
      b[8] = (b[8]! & 0x3f) | 0x80
      const h = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
      return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`
    })
  }
}

installPolyfills()
