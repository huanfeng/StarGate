/** favicon 中的白色图形:24x24 视口的 SVG path;stroke>0 时按线宽描边,否则填充。 */
export interface FaviconGlyph {
  d: string
  stroke?: number
}
const STAR: FaviconGlyph = { d: 'M12 2.5l2.7 6.6 7.1.6-5.4 4.6 1.7 6.9L12 17.6 5.9 21.2l1.7-6.9L2.2 9.7l7.1-.6z' }
let glyph: FaviconGlyph | null = null

/** 应用可替换默认的五角星(在 initTheme 之前调用),与自己的 Logo 保持一致。 */
export function setFaviconGlyph(g: FaviconGlyph) {
  glyph = g
}

/** 按当前主题色(--accent → --accent-2 渐变)绘制 favicon,与界面里的 Logo 保持一致。 */
export function syncFavicon() {
  if (typeof document === 'undefined') return
  const cs = getComputedStyle(document.documentElement)
  const c1 = cs.getPropertyValue('--accent').trim()
  const c2 = cs.getPropertyValue('--accent-2').trim()
  if (!c1 || !c2) return
  const canvas = document.createElement('canvas')
  canvas.width = canvas.height = 64
  const ctx = canvas.getContext('2d')
  if (!ctx) return // 不支持绘制(如测试环境)时保留静态图标
  const g = ctx.createLinearGradient(0, 0, 64, 64)
  try {
    g.addColorStop(0, c1)
    g.addColorStop(1, c2)
  } catch {
    return // 浏览器不认这种颜色写法
  }
  const r = 18
  ctx.fillStyle = g
  ctx.beginPath()
  ctx.roundRect(0, 0, 64, 64, r)
  ctx.fill()
  ctx.fillStyle = '#fff'
  ctx.beginPath()
  const s = 64 / 24
  if (glyph) {
    // 自定义图形:按 24 视口缩放到 64,四周留白
    ctx.scale(s * 0.66, s * 0.66)
    ctx.translate(12 / 0.66 - 12, 12 / 0.66 - 12)
    if (glyph.stroke) {
      ctx.strokeStyle = '#fff'
      ctx.lineWidth = glyph.stroke
      ctx.lineCap = 'round'
      ctx.lineJoin = 'round'
      ctx.stroke(new Path2D(glyph.d))
    } else ctx.fill(new Path2D(glyph.d))
  } else {
    // 与 Logo 同一颗星(24x24 视口缩放到 64,居中留白)
    ctx.scale(s * 0.62, s * 0.62)
    ctx.translate(12 / 0.62 - 12, 12 / 0.62 - 12 - 0.15) // 五角星重心比外框中心低,整体上移一点做视觉居中
    ctx.fill(new Path2D(STAR.d))
  }
  const url = canvas.toDataURL('image/png')
  let link = document.querySelector<HTMLLinkElement>('link[rel="icon"]')
  if (!link) {
    link = document.createElement('link')
    link.rel = 'icon'
    document.head.appendChild(link)
  }
  link.type = 'image/png'
  link.href = url
}
