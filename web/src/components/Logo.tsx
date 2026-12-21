import { Logo as StarLogo } from '@star/ui'

export const APP_NAME = 'StarGate'
/** 本地存储 key 的前缀(主题、主题色);public/theme-init.js 里的前缀要保持一致 */
export const STORAGE_PREFIX = 'stargate'
/** 图形:一条入口流量在网关处分流为直连与代理两路(24x24,描边) */
export const LOGO_GLYPH = { d: 'M3 12h5M8 12c3.5 0 4.5-6 9-6h3M8 12c3.5 0 4.5 6 9 6h3M18 3.5 20.5 6 18 8.5M18 15.5l2.5 2.5-2.5 2.5', stroke: 2.1 }

export function Logo({ className, withText = true }: { className?: string; withText?: boolean }) {
  return <StarLogo name={APP_NAME} glyph={LOGO_GLYPH} className={className} withText={withText} />
}
