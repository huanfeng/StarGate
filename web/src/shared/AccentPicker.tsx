import * as M from '@radix-ui/react-dropdown-menu'
import { Check, Palette } from 'lucide-react'
import { motion } from 'motion/react'
import { ACCENTS, setAccent, useAccent } from './lib/theme'
import { spring } from './lib/motion'
import { Tooltip } from './ui/tooltip'

export function AccentPicker() {
  const current = useAccent()
  return (
    <M.Root>
      <Tooltip content="主题色">
        <M.Trigger asChild>
          <motion.button
            whileTap={{ scale: 0.9 }}
            transition={spring.snappy}
            className="grid size-9 place-items-center rounded-xl text-muted transition-colors hover:bg-surface-hover hover:text-text data-[state=open]:bg-surface-hover"
            aria-label="主题色"
          >
            <Palette className="size-[18px]" />
          </motion.button>
        </M.Trigger>
      </Tooltip>
      <M.Portal>
        <M.Content
          align="end"
          sideOffset={8}
          className="z-[60] w-56 origin-[var(--radix-dropdown-menu-content-transform-origin)] rounded-2xl border border-border bg-surface p-3 shadow-lg data-[state=open]:animate-[pop_0.16s_ease-out]"
        >
          <div className="mb-2 px-1 text-xs font-medium text-muted">主题色</div>
          <div className="grid grid-cols-3 gap-2">
            {ACCENTS.map((a) => (
              <M.Item
                key={a.id}
                onSelect={(e) => {
                  e.preventDefault()
                  setAccent(a.id)
                }}
                className="group flex cursor-pointer flex-col items-center gap-1.5 rounded-xl p-2 text-xs outline-none data-[highlighted]:bg-surface-hover"
              >
                <motion.span
                  whileHover={{ scale: 1.12 }}
                  transition={spring.snappy}
                  className="grid size-8 place-items-center rounded-full shadow-sm ring-2 ring-offset-2 ring-offset-surface"
                  style={{ background: a.swatch, ['--tw-ring-color' as string]: current === a.id ? a.swatch : 'transparent' }}
                >
                  {current === a.id && <Check className="size-4 text-white" />}
                </motion.span>
                <span className={current === a.id ? 'font-medium text-text' : 'text-muted'}>{a.label}</span>
              </M.Item>
            ))}
          </div>
        </M.Content>
      </M.Portal>
    </M.Root>
  )
}
