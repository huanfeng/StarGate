import { cn } from '../shared/lib/cn'

/** PGM 图形:一条入口流量在网关处分流为直连与代理两路 */
export const LOGO_PATH = 'M3 12h5M8 12c3.5 0 4.5-6 9-6h3M8 12c3.5 0 4.5 6 9 6h3M18 3.5 20.5 6 18 8.5M18 15.5l2.5 2.5-2.5 2.5'
export const LOGO_STROKE = 2.1

export function Logo({ className, withText = true }: { className?: string; withText?: boolean }) {
  return (
    <span className={cn('inline-flex items-center gap-2.5 font-semibold tracking-tight', className)}>
      <span className="grid size-8 shrink-0 place-items-center rounded-[10px] bg-brand shadow-md">
        <svg
          viewBox="0 0 24 24"
          className="size-[19px]"
          fill="none"
          stroke="white"
          strokeWidth={LOGO_STROKE}
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden
        >
          <path d={LOGO_PATH} />
        </svg>
      </span>
      {withText && <span className="truncate text-[17px]">PGM</span>}
    </span>
  )
}
