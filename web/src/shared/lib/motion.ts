/**
 * 统一的动效令牌。所有组件只从这里取时长、缓动与弹簧参数,
 * 这样整个应用的"手感"可以在一处调整。
 * 系统开启「减少动态效果」时由 <MotionConfig reducedMotion="user"> 统一降级。
 */
import type { Transition, Variants } from 'motion/react'

export const ease = {
  /** 出场:快进缓停,默认选择 */
  out: [0.22, 1, 0.36, 1] as const,
  /** 入场/离场的对称曲线 */
  inOut: [0.65, 0, 0.35, 1] as const,
}

export const duration = { fast: 0.15, base: 0.24, slow: 0.42 }

export const spring = {
  /** 按钮、开关、小元素:干脆、几乎无回弹 */
  snappy: { type: 'spring', stiffness: 520, damping: 38, mass: 0.8 } as Transition,
  /** 面板、对话框、列表重排:柔和 */
  gentle: { type: 'spring', stiffness: 280, damping: 30, mass: 0.9 } as Transition,
  /** 拖拽落位、共享元素:轻微回弹 */
  bouncy: { type: 'spring', stiffness: 360, damping: 22, mass: 0.9 } as Transition,
}

export const tween = {
  fast: { duration: duration.fast, ease: ease.out } as Transition,
  base: { duration: duration.base, ease: ease.out } as Transition,
  slow: { duration: duration.slow, ease: ease.out } as Transition,
}

/** 页面切换:轻微上浮 + 淡入 */
export const pageVariants: Variants = {
  // 入场从上方落下(负向位移不会撑大滚动区域,避免切页时滚动条闪现)
  initial: { opacity: 0, y: -8 },
  animate: { opacity: 1, y: 0, transition: tween.base },
  exit: { opacity: 0, y: -6, transition: { duration: 0.1, ease: ease.inOut } },
}

/** 列表容器:子项依次入场 */
export const staggerContainer = (stagger = 0.035, delay = 0): Variants => ({
  hidden: {},
  show: { transition: { staggerChildren: stagger, delayChildren: delay } },
})

export const staggerItem: Variants = {
  hidden: { opacity: 0, y: 12, scale: 0.985 },
  show: { opacity: 1, y: 0, scale: 1, transition: spring.gentle },
  exit: { opacity: 0, scale: 0.96, transition: { duration: duration.fast } },
}

/** 浮层(对话框/菜单)入场 */
export const popVariants: Variants = {
  hidden: { opacity: 0, scale: 0.96, y: 8 },
  show: { opacity: 1, scale: 1, y: 0, transition: spring.gentle },
  exit: { opacity: 0, scale: 0.97, y: 4, transition: { duration: duration.fast, ease: ease.inOut } },
}

export const overlayVariants: Variants = {
  hidden: { opacity: 0 },
  show: { opacity: 1, transition: { duration: duration.base } },
  exit: { opacity: 0, transition: { duration: duration.fast } },
}

/** 按压/悬停反馈 */
export const press = { whileTap: { scale: 0.97 }, transition: spring.snappy }
