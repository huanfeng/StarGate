import * as D from '@radix-ui/react-dialog'
import { AnimatePresence, motion } from 'motion/react'
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { Button } from './button'
import { overlayVariants, popVariants } from '../lib/motion'

/**
 * 应用内确认框(替代浏览器自带的 confirm)。
 * 直接基于 Radix,不依赖 ui/dialog.tsx,这样 Dialog 自己也能用它;z-index 高于普通对话框(z-50),可叠在其上。
 * 危险操作(danger)默认聚焦「取消」,其余聚焦确认按钮;Esc/点外部 = 取消。
 */
export function ConfirmPrompt({
  open,
  title,
  body,
  confirmLabel = '确定',
  cancelLabel = '取消',
  danger,
  onConfirm,
  onCancel,
}: {
  open: boolean
  title: string
  body?: ReactNode
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
  onConfirm: () => void
  onCancel: () => void
}) {
  const cancelRef = useRef<HTMLButtonElement>(null)
  const okRef = useRef<HTMLButtonElement>(null)
  const prevFocus = useRef<HTMLElement | null>(null) // 没有 Trigger,关闭后手动把焦点还给打开前的元素
  return (
    <D.Root open={open} onOpenChange={(o) => !o && onCancel()}>
      <AnimatePresence>
        {open && (
          <D.Portal forceMount>
            <D.Overlay asChild forceMount>
              <motion.div
                className="fixed inset-0 z-[60] bg-black/40 backdrop-blur-[3px]"
                variants={overlayVariants}
                initial="hidden"
                animate="show"
                exit="exit"
              />
            </D.Overlay>
            <div className="fixed inset-0 z-[60] grid place-items-center overflow-y-auto p-4">
              <D.Content
                asChild
                forceMount
                aria-describedby={undefined}
                onOpenAutoFocus={(e) => {
                  e.preventDefault()
                  prevFocus.current = document.activeElement as HTMLElement | null
                  ;(danger ? cancelRef : okRef).current?.focus()
                }}
                onCloseAutoFocus={(e) => {
                  e.preventDefault()
                  if (prevFocus.current?.isConnected) prevFocus.current.focus()
                }}
              >
                <motion.div
                  variants={popVariants}
                  initial="hidden"
                  animate="show"
                  exit="exit"
                  className="relative flex w-full max-w-sm flex-col rounded-2xl border border-border bg-surface shadow-lg outline-none"
                >
                  <div className="border-b border-border px-6 py-4">
                    <D.Title className="text-base font-semibold">{title}</D.Title>
                  </div>
                  {body && <div className="px-6 py-5 text-[13px] leading-relaxed text-muted">{body}</div>}
                  <div className="flex items-center justify-end gap-2 border-t border-border px-6 py-3.5">
                    <Button ref={cancelRef} onClick={onCancel}>
                      {cancelLabel}
                    </Button>
                    <Button ref={okRef} variant={danger ? 'danger' : 'primary'} onClick={onConfirm}>
                      {confirmLabel}
                    </Button>
                  </div>
                </motion.div>
              </D.Content>
            </div>
          </D.Portal>
        )}
      </AnimatePresence>
    </D.Root>
  )
}

export interface ConfirmOptions {
  title: string
  body?: ReactNode
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
}

interface Pending extends ConfirmOptions {
  resolve: (ok: boolean) => void
}

/** Promise 风格的确认:`if (await confirm({...})) ...`;组件里渲染一次 `{confirmNode}`。 */
export function useConfirm(): {
  confirm: (o: ConfirmOptions) => Promise<boolean>
  confirmNode: ReactNode
  /** 当前是否有待确认的提示(用于让全局快捷键让路) */
  pending: boolean
  /** 把挂起的确认当作取消(resolve false)并关闭;拥有者关闭时调用,避免下次打开残留 */
  dismiss: () => void
} {
  const [pending, setPending] = useState<Pending | null>(null)
  // 关闭动画期间保留上一次的文案,避免内容闪成空白
  const lastRef = useRef<ConfirmOptions | null>(null)
  const pendingRef = useRef<Pending | null>(null)

  const settle = useCallback((ok: boolean) => {
    const p = pendingRef.current
    pendingRef.current = null
    setPending(null)
    p?.resolve(ok)
  }, [])

  const confirm = useCallback((o: ConfirmOptions) => {
    return new Promise<boolean>((resolve) => {
      pendingRef.current?.resolve(false) // 新的覆盖旧的
      const p = { ...o, resolve }
      pendingRef.current = p
      lastRef.current = o
      setPending(p)
    })
  }, [])

  useEffect(() => () => pendingRef.current?.resolve(false), [])

  const shown = pending ?? lastRef.current
  const confirmNode = shown ? (
    <ConfirmPrompt
      open={!!pending}
      title={shown.title}
      body={shown.body}
      confirmLabel={shown.confirmLabel}
      cancelLabel={shown.cancelLabel}
      danger={shown.danger}
      onConfirm={() => settle(true)}
      onCancel={() => settle(false)}
    />
  ) : null
  return { confirm, confirmNode, pending: !!pending, dismiss: () => settle(false) }
}
