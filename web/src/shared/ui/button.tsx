import { Slot } from '@radix-ui/react-slot'
import { cva, type VariantProps } from 'class-variance-authority'
import { motion } from 'motion/react'
import { forwardRef, type ComponentProps, type ReactNode } from 'react'
import { Loader2 } from 'lucide-react'
import { cn } from '../lib/cn'
import { Tooltip } from './tooltip'
import { spring } from '../lib/motion'

const button = cva(
  'relative inline-flex select-none items-center justify-center gap-2 whitespace-nowrap rounded-xl text-sm font-medium outline-none transition-colors disabled:pointer-events-none disabled:opacity-50',
  {
    variants: {
      variant: {
        primary: 'bg-brand text-accent-fg shadow-sm hover:brightness-110',
        secondary: 'border border-border bg-surface text-text shadow-sm hover:bg-surface-hover',
        ghost: 'text-muted hover:bg-surface-hover hover:text-text',
        danger: 'bg-danger text-white shadow-sm hover:brightness-110',
        soft: 'bg-accent-soft text-accent hover:brightness-95',
      },
      size: { sm: 'h-8 px-3 text-[13px]', md: 'h-9 px-4', lg: 'h-11 px-6 text-[15px]', icon: 'size-9' },
    },
    defaultVariants: { variant: 'secondary', size: 'md' },
  },
)

export interface ButtonProps extends Omit<ComponentProps<typeof motion.button>, 'ref' | 'children' | 'title'>, VariantProps<typeof button> {
  children?: ReactNode
  loading?: boolean
  asChild?: boolean
  /** 悬停提示(项目统一的提示样式,不用原生 title);按钮禁用时也会显示 */
  tooltip?: ReactNode
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button({ tooltip, ...rest }, ref) {
  const el = <BaseButton ref={ref} {...rest} />
  if (tooltip === undefined || tooltip === null || tooltip === '' || tooltip === false) return el
  // 禁用的按钮收不到鼠标事件(pointer-events: none),包一层 span 来承接悬停
  const blocked = rest.disabled || rest.loading
  return <Tooltip content={tooltip}>{blocked ? <span className="inline-flex">{el}</span> : el}</Tooltip>
})

const BaseButton = forwardRef<HTMLButtonElement, Omit<ButtonProps, 'tooltip'>>(function BaseButton(
  { className, variant, size, loading, asChild, children, disabled, ...props },
  ref,
) {
  if (asChild) {
    return (
      <Slot className={cn(button({ variant, size }), className)} {...(props as object)}>
        {children}
      </Slot>
    )
  }
  return (
    <motion.button
      ref={ref}
      whileTap={{ scale: 0.97 }}
      transition={spring.snappy}
      className={cn(button({ variant, size }), className)}
      disabled={disabled || loading}
      {...props}
    >
      {loading && <Loader2 className="size-4 animate-spin" />}
      {children}
    </motion.button>
  )
})
