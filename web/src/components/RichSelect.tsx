import * as S from '@radix-ui/react-select'
import { Check, ChevronDown } from 'lucide-react'
import type { ReactNode } from 'react'
import { inputClass } from '../shared/ui/input'
import { cn } from '../shared/lib/cn'

export interface RichOption {
  value: string
  /** 选项里和选中后显示的内容(可以带徽章) */
  label: ReactNode
  /** 纯文本形式:用于键盘搜索 */
  text: string
  hint?: string
}

/**
 * 和 shared 的 Select 一样,但选项可以是徽章等富内容(shared 的只能放字符串)。
 * 长列表限制在屏幕内可滚动(见 app.css)。
 */
export function RichSelect({
  value,
  onValueChange,
  options,
  placeholder,
  className,
  disabled,
}: {
  value: string
  onValueChange: (v: string) => void
  options: RichOption[]
  placeholder?: string
  className?: string
  disabled?: boolean
}) {
  return (
    <S.Root value={value} onValueChange={onValueChange} disabled={disabled}>
      <S.Trigger
        className={cn(
          inputClass,
          'flex h-auto min-h-9 items-center justify-between gap-2 py-1.5 text-left [&>span:first-child]:min-w-0 [&>span:first-child]:whitespace-normal [&>span:first-child]:break-all',
          className,
        )}
      >
        <S.Value placeholder={placeholder} />
        <S.Icon>
          <ChevronDown className="size-4 shrink-0 text-muted" />
        </S.Icon>
      </S.Trigger>
      <S.Portal>
        <S.Content
          position="popper"
          sideOffset={6}
          className="z-[60] w-[var(--radix-select-trigger-width)] origin-[var(--radix-select-content-transform-origin)] overflow-hidden rounded-xl border border-border bg-surface p-1 shadow-lg data-[state=open]:animate-[pop_0.16s_ease-out]"
        >
          <S.Viewport>
            {options.map((o) => (
              <S.Item
                key={o.value}
                value={o.value}
                textValue={o.text}
                className="relative flex cursor-pointer select-none items-center rounded-lg py-2 pl-3 pr-8 text-sm outline-none data-[highlighted]:bg-surface-hover"
              >
                <div className="flex min-w-0 flex-col">
                  <S.ItemText>{o.label}</S.ItemText>
                  {o.hint && <span className="mt-0.5 text-xs leading-snug text-muted">{o.hint}</span>}
                </div>
                <S.ItemIndicator className="absolute right-2.5">
                  <Check className="size-4 text-accent" />
                </S.ItemIndicator>
              </S.Item>
            ))}
          </S.Viewport>
        </S.Content>
      </S.Portal>
    </S.Root>
  )
}
