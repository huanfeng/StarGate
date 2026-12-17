import { AnimatePresence, motion } from 'motion/react'
import { Monitor, Moon, Sun } from 'lucide-react'
import { setTheme, useTheme, type ThemeMode } from './lib/theme'
import { Tooltip } from './ui/tooltip'
import { spring } from './lib/motion'

const order: ThemeMode[] = ['light', 'dark', 'system']
const meta = {
  light: { icon: Sun, label: '浅色' },
  dark: { icon: Moon, label: '深色' },
  system: { icon: Monitor, label: '跟随系统' },
}

export function ThemeToggle() {
  const mode = useTheme()
  const Icon = meta[mode].icon
  return (
    <Tooltip content={`主题:${meta[mode].label}`}>
      <motion.button
        whileTap={{ scale: 0.9, rotate: 15 }}
        transition={spring.snappy}
        onClick={() => setTheme(order[(order.indexOf(mode) + 1) % order.length]!)}
        className="grid size-9 place-items-center rounded-xl text-muted transition-colors hover:bg-surface-hover hover:text-text"
        aria-label="切换主题"
      >
        <AnimatePresence mode="wait" initial={false}>
          <motion.span
            key={mode}
            initial={{ opacity: 0, rotate: -60, scale: 0.6 }}
            animate={{ opacity: 1, rotate: 0, scale: 1 }}
            exit={{ opacity: 0, rotate: 60, scale: 0.6 }}
            transition={{ duration: 0.18 }}
            className="grid place-items-center"
          >
            <Icon className="size-[18px]" />
          </motion.span>
        </AnimatePresence>
      </motion.button>
    </Tooltip>
  )
}
