import { cn } from '../shared/lib/cn'

/** 分段切换(标签页 / 模式选择) */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  className,
  size = 'md',
  disabled,
}: {
  value: T
  onChange: (v: T) => void
  options: readonly (readonly [T, string])[]
  className?: string
  size?: 'sm' | 'md'
  disabled?: boolean
}) {
  return (
    <div role="tablist" className={cn('inline-flex w-fit flex-wrap rounded-xl bg-surface-2 p-1', className)}>
      {options.map(([k, label]) => (
        <button
          key={k}
          role="tab"
          type="button"
          aria-selected={value === k}
          disabled={disabled}
          onClick={() => onChange(k)}
          className={cn(
            'rounded-lg font-medium transition-colors disabled:opacity-60',
            size === 'sm' ? 'px-3 py-1 text-[13px]' : 'px-4 py-1.5 text-sm',
            value === k ? 'bg-surface text-text shadow-sm' : 'text-muted hover:text-text',
          )}
        >
          {label}
        </button>
      ))}
    </div>
  )
}
