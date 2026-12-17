import { createContext, useContext, type ReactNode } from 'react'
import { Info } from 'lucide-react'
import { createPortal } from 'react-dom'
import { cn } from './lib/cn'
import { Tooltip } from './ui/tooltip'

/** 顶栏里供页面「投递」标题与操作的两个挂载点,由 AppShell 提供。 */
export interface TopBarSlots {
  title: HTMLElement | null
  actions: HTMLElement | null
}
export const TopBarContext = createContext<TopBarSlots>({ title: null, actions: null })

/**
 * 页面标题与主操作放进顶栏(而不是占用内容区顶部)。
 * 用法:<TopBar title="站点设置" desc="…" actions={<Button/>} />
 */
export function TopBar({ title, desc, actions, mobileOnly }: { title: string; desc?: string; actions?: ReactNode; mobileOnly?: boolean }) {
  const slots = useContext(TopBarContext)
  return (
    <>
      {slots.title &&
        createPortal(
          <div data-topbar-title className={cn('flex min-w-0 items-center gap-2', mobileOnly && 'md:hidden')}>
            <h1 className="truncate text-lg font-semibold tracking-tight">{title}</h1>
            {desc && (
              <Tooltip content={<span className="block max-w-xs leading-relaxed">{desc}</span>}>
                <button
                  type="button"
                  aria-label={`关于${title}`}
                  className="grid size-6 shrink-0 place-items-center rounded-full max-md:-mx-1.5 max-md:size-9 text-muted transition-colors hover:bg-surface-hover hover:text-text"
                >
                  <Info className="size-4" />
                </button>
              </Tooltip>
            )}
          </div>,
          slots.title,
        )}
      {actions && slots.actions && createPortal(actions, slots.actions)}
    </>
  )
}
