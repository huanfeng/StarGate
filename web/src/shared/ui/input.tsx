import { forwardRef, type ComponentProps } from 'react'
import { cn } from '../lib/cn'

export const inputClass =
  'h-9 w-full rounded-xl border border-border bg-surface px-3 text-sm text-text shadow-sm outline-none transition-[border-color,box-shadow] placeholder:text-muted/70 hover:border-accent/40 focus:border-accent focus:ring-focus disabled:opacity-50'

export const Input = forwardRef<HTMLInputElement, ComponentProps<'input'>>(function Input({ className, ...props }, ref) {
  return <input ref={ref} className={cn(inputClass, className)} {...props} />
})

export const Textarea = forwardRef<HTMLTextAreaElement, ComponentProps<'textarea'>>(function Textarea({ className, ...props }, ref) {
  return <textarea ref={ref} className={cn(inputClass, 'h-auto min-h-20 py-2', className)} {...props} />
})
