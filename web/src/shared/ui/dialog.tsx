import * as D from '@radix-ui/react-dialog'
import { AnimatePresence, motion } from 'motion/react'
import { X } from 'lucide-react'
import { useEffect, type ReactNode } from 'react'
import { cn } from '../lib/cn'
import { useConfirm, type ConfirmOptions } from './confirm'
import { overlayVariants, popVariants } from '../lib/motion'

/** 放弃未保存修改的确认文案(Dialog 的 X 与各表单的「取消」共用) */
export const DISCARD_CONFIRM: ConfirmOptions = {
  title: '放弃未保存的修改?',
  body: '关闭后,已填写的内容将丢失。',
  confirmLabel: '放弃修改',
  cancelLabel: '继续编辑',
  danger: true,
}

/** 带进出场动画的对话框;open 由调用方控制。 */
export function Dialog({
  open,
  onOpenChange,
  title,
  description,
  children,
  footer,
  className,
  bodyClassName,
  dirty,
  busy,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description?: ReactNode
  children: ReactNode
  footer?: ReactNode
  className?: string
  /** 正文容器的 class;默认 `min-h-0 flex-1 overflow-y-auto px-6 py-5`(整体滚动) */
  bodyClassName?: string
  /** 有未保存的修改:点外部/按 Esc 不关闭,点 X 需确认 */
  dirty?: boolean
  /** 有请求进行中(如保存):点外部/Esc/X 都不关闭 */
  busy?: boolean
}) {
  const { confirm: ask, confirmNode, dismiss } = useConfirm()
  // 对话框关闭(含被外部关掉)时清掉挂起的确认,避免下次打开又冒出来
  useEffect(() => {
    if (!open) dismiss()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])
  return (
    <D.Root open={open} onOpenChange={onOpenChange}>
      <AnimatePresence>
        {open && (
          <D.Portal forceMount>
            <D.Overlay asChild forceMount>
              <motion.div
                className="fixed inset-0 z-50 bg-black/40 backdrop-blur-[3px]"
                variants={overlayVariants}
                initial="hidden"
                animate="show"
                exit="exit"
              />
            </D.Overlay>
            <div className="fixed inset-0 z-50 grid grid-cols-[minmax(0,1fr)] place-items-center overflow-y-auto p-4">
              <D.Content
                asChild
                forceMount
                aria-describedby={undefined}
                onInteractOutside={(e) => (dirty || busy) && e.preventDefault()}
                onEscapeKeyDown={(e) => (dirty || busy) && e.preventDefault()}
              >
                <motion.div
                  variants={popVariants}
                  initial="hidden"
                  animate="show"
                  exit="exit"
                  className={cn(
                    'relative flex max-h-[min(90vh,52rem)] max-md:max-h-[calc(100dvh-2rem)] w-full max-w-lg flex-col rounded-2xl border border-border bg-surface shadow-lg outline-none',
                    className,
                  )}
                >
                  <div className="flex items-start justify-between gap-4 border-b border-border px-6 py-4 max-md:px-4">
                    <div>
                      <D.Title className="text-base font-semibold">{title}</D.Title>
                      {description && <D.Description className="mt-0.5 text-[13px] text-muted">{description}</D.Description>}
                    </div>
                    <D.Close
                      onClick={(e) => {
                        if (busy) return e.preventDefault()
                        if (!dirty) return
                        e.preventDefault()
                        void ask(DISCARD_CONFIRM).then((ok) => ok && onOpenChange(false))
                      }}
                      className="-mr-2 -mt-1 grid size-8 place-items-center max-md:size-9 rounded-lg text-muted transition-colors hover:bg-surface-hover hover:text-text"
                    >
                      <X className="size-4" />
                      <span className="sr-only">关闭</span>
                    </D.Close>
                  </div>
                  <div className={bodyClassName ?? 'min-h-0 flex-1 overflow-y-auto px-6 py-5 max-md:px-4'}>{children}</div>
                  {footer && (
                    <div className="flex items-center justify-end gap-2 border-t border-border px-6 py-3.5 max-md:px-4 max-md:pb-[max(0.875rem,env(safe-area-inset-bottom))]">
                      {footer}
                    </div>
                  )}
                </motion.div>
              </D.Content>
            </div>
          </D.Portal>
        )}
      </AnimatePresence>
      {confirmNode}
    </D.Root>
  )
}
