import * as P from '@radix-ui/react-popover'
import type { ReactNode } from 'react'
import { cn } from '../lib/cn'

/** 气泡确认等轻量浮层。trigger 为触发元素(asChild)。 */
export function Popover({
  trigger,
  children,
  open,
  onOpenChange,
  side = 'top',
  align = 'center',
  className,
}: {
  trigger: ReactNode
  children: ReactNode
  open?: boolean
  onOpenChange?: (o: boolean) => void
  side?: 'top' | 'bottom' | 'left' | 'right'
  align?: 'start' | 'center' | 'end'
  className?: string
}) {
  return (
    <P.Root open={open} onOpenChange={onOpenChange}>
      <P.Trigger asChild>{trigger}</P.Trigger>
      <P.Portal>
        <P.Content
          side={side}
          align={align}
          sideOffset={8}
          collisionPadding={12}
          className={cn(
            'z-[70] w-60 rounded-xl border border-border bg-surface p-3.5 text-sm shadow-lg outline-none data-[state=open]:animate-[pop_0.14s_ease-out]',
            className,
          )}
        >
          {children}
          <P.Arrow className="fill-surface stroke-border" width={12} height={6} />
        </P.Content>
      </P.Portal>
    </P.Root>
  )
}
export const PopoverClose = P.Close
