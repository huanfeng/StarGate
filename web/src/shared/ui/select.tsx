import * as S from '@radix-ui/react-select'
import { Check, ChevronDown } from 'lucide-react'
import { inputClass } from './input'
import { cn } from '../lib/cn'

export interface Option {
  value: string
  label: string
  hint?: string
}

export function Select({
  value,
  onValueChange,
  options,
  placeholder,
  className,
  disabled,
  id,
}: {
  id?: string
  value: string
  onValueChange: (v: string) => void
  options: Option[]
  placeholder?: string
  className?: string
  disabled?: boolean
}) {
  return (
    <S.Root value={value} onValueChange={onValueChange} disabled={disabled}>
      <S.Trigger id={id} className={cn(inputClass, 'flex items-center justify-between gap-2 text-left', className)}>
        <S.Value placeholder={placeholder} />
        <S.Icon>
          <ChevronDown className="size-4 text-muted" />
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
                className="relative flex cursor-pointer select-none items-center rounded-lg py-2 pl-3 pr-8 text-sm outline-none data-[highlighted]:bg-surface-hover"
              >
                {/* 说明放在第二行,各选项高度可以不同,长说明不会把布局撑坏 */}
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
