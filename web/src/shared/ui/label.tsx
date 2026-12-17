import * as L from '@radix-ui/react-label'
import { cloneElement, isValidElement, useId, type ComponentProps, type ReactElement, type ReactNode } from 'react'
import { cn } from '../lib/cn'

export function Label({ className, ...props }: ComponentProps<typeof L.Root>) {
  return <L.Root className={cn('text-[13px] font-medium text-text', className)} {...props} />
}

/** 表单项:标签 + 控件 + 说明/错误 */
export function Field({
  label,
  hint,
  error,
  required,
  children,
  className,
}: {
  label: string
  hint?: ReactNode
  error?: string
  required?: boolean
  children: ReactNode
  className?: string
}) {
  const id = useId()
  // 把 label 与控件关联起来(读屏与点击标签聚焦);控件自带 id 时沿用它
  let control = children
  let controlId = id
  if (isValidElement(children)) {
    const el = children as ReactElement<{ id?: string }>
    controlId = el.props.id ?? id
    control = cloneElement(el, { id: controlId })
  }
  return (
    <div className={cn('grid content-start gap-1.5', className)}>
      <Label htmlFor={controlId}>
        {label}
        {required && <span className="ml-0.5 text-danger">*</span>}
      </Label>
      {control}
      {error ? <p className="text-xs text-danger">{error}</p> : hint && <p className="text-xs leading-relaxed text-muted">{hint}</p>}
    </div>
  )
}
