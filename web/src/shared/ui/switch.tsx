import * as S from '@radix-ui/react-switch'
import { motion } from 'motion/react'
import type { ComponentProps } from 'react'
import { cn } from '../lib/cn'
import { spring } from '../lib/motion'

export function Switch({ className, checked, ...props }: ComponentProps<typeof S.Root>) {
  return (
    <S.Root
      checked={checked}
      className={cn(
        'relative inline-flex h-6 w-11 shrink-0 items-center rounded-full border border-transparent bg-border p-0.5 outline-none transition-colors data-[state=checked]:bg-brand disabled:opacity-50',
        // 手机上把可点区域纵向扩到 ≥36px(外观不变)
        "max-md:before:absolute max-md:before:-inset-y-2.5 max-md:before:inset-x-0 max-md:before:content-['']",
        className,
      )}
      {...props}
    >
      <S.Thumb asChild>
        <motion.span layout transition={spring.snappy} className={cn('block size-5 rounded-full bg-white shadow-md', checked ? 'ml-auto' : 'ml-0')} />
      </S.Thumb>
    </S.Root>
  )
}
