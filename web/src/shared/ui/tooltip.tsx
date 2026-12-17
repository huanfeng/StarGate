import { Slot } from '@radix-ui/react-slot'
import {
  forwardRef,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ElementType,
  type FocusEvent,
  type HTMLAttributes,
  type PointerEvent,
  type ReactNode,
  type Ref,
} from 'react'
import { createPortal } from 'react-dom'

/**
 * 悬停提示的唯一实现。项目里**不使用浏览器原生的 title 提示**(样式不一致、延迟长、深色模式下突兀),
 * 统一用下面三种写法(有测试扫描源码,发现原生 title 会失败):
 *
 *   1. 按钮:      <Button tooltip="刷新">…</Button>(禁用的按钮也能显示提示)
 *   2. 任意元素:  <Tooltip content="说明"><span>…</span></Tooltip>(子元素需能接收 ref,如原生元素或 forwardRef 组件)
 *   3. 会被截断的文字:<TruncateText className="truncate">{name}</TruncateText>(只在真的显示不全时提示全文)
 *
 * 注意:
 * - 图标按钮仍要写 aria-label:提示只是给鼠标用户看的,读屏软件读的是 aria-label。
 * - 触屏设备上不显示悬停提示(与原生行为一致),重要信息不要只放在提示里。
 * - 不要把提示加在包含按钮等可交互子元素的容器上(如整个标题栏),会和子元素自己的提示叠在一起;加在具体的文字或按钮上。
 *
 * 实现说明:自己实现而不用 Radix Tooltip——列表里每行都有提示,Radix 每个实例都要挂一套状态和全局监听,
 * 300 行的列表首屏渲染慢约 60%;这里平时只有一个 state,悬停时才创建浮层,且不改变子元素的挂载结构。
 */

const DELAY = 250
/** 刚关掉一个提示后很快移到下一个,直接显示,不再等待(连续浏览一排按钮时更顺手) */
const SKIP_DELAY = 300
let lastClosedAt = 0

/** 兼容旧代码:提示不再需要外层 Provider,这里原样渲染子元素 */
export function TooltipProvider({ children }: { children: ReactNode; delayDuration?: number }) {
  return <>{children}</>
}

export interface TooltipProps extends Omit<HTMLAttributes<HTMLElement>, 'content'> {
  /** 提示内容;为空(undefined / null / '' / false)时不显示提示,直接渲染子元素 */
  content: ReactNode
  children: ReactNode
  side?: 'top' | 'right' | 'bottom' | 'left'
  align?: 'start' | 'center' | 'end'
  /** 受控打开;一般不需要 */
  open?: boolean
  onOpenChange?: (open: boolean) => void
}

const isEmpty = (c: ReactNode) => c === undefined || c === null || c === '' || c === false

function compose<E>(a: ((e: E) => void) | undefined, b: (e: E) => void) {
  return (e: E) => {
    a?.(e)
    b(e)
  }
}

function assignRefs<T>(...refs: (Ref<T> | undefined)[]) {
  return (node: T | null) => {
    for (const r of refs) {
      if (typeof r === 'function') r(node)
      else if (r) (r as { current: T | null }).current = node
    }
  }
}

/** 键盘聚焦时是否弹提示:只对按钮等控件;输入框聚焦是为了打字,弹提示会挡住内容并吞掉 Esc */
function showOnFocus(el: HTMLElement) {
  if (el.matches('input, textarea, select') || el.isContentEditable) return false
  try {
    return el.matches(':focus-visible') // 鼠标点击带来的聚焦不弹
  } catch {
    return true
  }
}

/**
 * 其余属性与 ref 会透传给子元素,所以 Tooltip 可以放在其他 asChild 触发器(如 Popover 的 trigger、
 * DropdownMenu.Trigger asChild)里面,点击、展开状态等照常生效。
 */
export const Tooltip = forwardRef<HTMLElement, TooltipProps>(function Tooltip(
  { content, children, side = 'top', align = 'center', open: openProp, onOpenChange, ...rest },
  ref,
) {
  const [innerOpen, setInnerOpen] = useState(false)
  const open = openProp ?? innerOpen
  const anchor = useRef<HTMLElement | null>(null)
  const timer = useRef<number | undefined>(undefined)
  const id = useId()

  const setOpen = (next: boolean) => {
    window.clearTimeout(timer.current)
    if (!next && open) lastClosedAt = Date.now()
    setInnerOpen(next)
    onOpenChange?.(next)
  }
  const show = () => {
    window.clearTimeout(timer.current)
    if (Date.now() - lastClosedAt < SKIP_DELAY) setOpen(true)
    else timer.current = window.setTimeout(() => setOpen(true), DELAY)
  }
  const hide = () => {
    window.clearTimeout(timer.current)
    if (open) setOpen(false)
  }

  useEffect(() => () => window.clearTimeout(timer.current), [])
  // 打开时:Esc 只关提示(不让外层对话框跟着关),滚动时关闭(位置已不准)
  const close = useRef(() => {})
  close.current = () => setOpen(false)
  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      e.stopPropagation()
      close.current()
    }
    const onScroll = () => close.current()
    window.addEventListener('keydown', onKey, true)
    window.addEventListener('scroll', onScroll, true)
    return () => {
      window.removeEventListener('keydown', onKey, true)
      window.removeEventListener('scroll', onScroll, true)
    }
  }, [open])

  if (isEmpty(content))
    return (
      <Slot ref={ref} {...rest}>
        {children}
      </Slot>
    )

  return (
    <>
      <Slot
        ref={assignRefs(ref, anchor)}
        {...rest}
        aria-describedby={open ? id : rest['aria-describedby']}
        onPointerEnter={compose(rest.onPointerEnter, (e: PointerEvent<HTMLElement>) => {
          if (e.pointerType !== 'touch') show()
        })}
        onPointerLeave={compose(rest.onPointerLeave, hide)}
        onPointerDown={compose(rest.onPointerDown, hide)}
        onFocus={compose(rest.onFocus, (e: FocusEvent<HTMLElement>) => {
          if (showOnFocus(e.currentTarget)) setOpen(true)
        })}
        onBlur={compose(rest.onBlur, hide)}
      >
        {children}
      </Slot>
      {open && anchor.current && createPortal(<Bubble id={id} anchor={anchor.current} side={side} align={align} content={content} />, document.body)}
    </>
  )
})

const GAP = 6
const PAD = 8
const clamp = (v: number, min: number, max: number) => Math.max(min, Math.min(v, max))

interface BubbleProps {
  id: string
  anchor: HTMLElement
  side: NonNullable<TooltipProps['side']>
  align: NonNullable<TooltipProps['align']>
  content: ReactNode
}

/** 浮层:相对触发元素定位,放不下时翻到对侧,并限制在视口内。 */
function Bubble({ id, anchor, side, align, content }: BubbleProps) {
  const ref = useRef<HTMLDivElement>(null)
  const [pos, setPos] = useState<{ top: number; left: number; side: string } | null>(null)

  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const a = anchor.getBoundingClientRect()
    const w = el.offsetWidth
    const h = el.offsetHeight
    const vw = window.innerWidth
    const vh = window.innerHeight
    let s: string = side
    if (s === 'top' && a.top - GAP - h < PAD) s = 'bottom'
    else if (s === 'bottom' && a.bottom + GAP + h > vh - PAD) s = 'top'
    else if (s === 'left' && a.left - GAP - w < PAD) s = 'right'
    else if (s === 'right' && a.right + GAP + w > vw - PAD) s = 'left'
    let top: number
    let left: number
    if (s === 'top' || s === 'bottom') {
      top = s === 'top' ? a.top - GAP - h : a.bottom + GAP
      left = align === 'start' ? a.left : align === 'end' ? a.right - w : a.left + a.width / 2 - w / 2
    } else {
      left = s === 'left' ? a.left - GAP - w : a.right + GAP
      top = align === 'start' ? a.top : align === 'end' ? a.bottom - h : a.top + a.height / 2 - h / 2
    }
    setPos({ top: clamp(top, PAD, vh - PAD - h), left: clamp(left, PAD, vw - PAD - w), side: s })
  }, [anchor, side, align, content])

  return (
    <div
      ref={ref}
      id={id}
      role="tooltip"
      data-side={pos?.side}
      style={{ position: 'fixed', top: pos?.top ?? 0, left: pos?.left ?? 0, visibility: pos ? 'visible' : 'hidden' }}
      className="pointer-events-none z-[70] max-w-xs animate-[pop_0.14s_ease-out] whitespace-pre-line break-words rounded-lg bg-text px-2.5 py-1.5 text-xs leading-relaxed text-bg shadow-md"
    >
      {content}
    </div>
  )
}

type TruncateTag = 'div' | 'span' | 'td' | 'p' | 'h1' | 'h2' | 'h3'

export interface TruncateTextProps {
  children: ReactNode
  /** 提示里显示的完整内容,默认就是 children */
  full?: ReactNode
  /** 渲染的元素,默认 div */
  as?: TruncateTag
  className?: string
}

/**
 * 可能被截断(truncate / line-clamp)的文字:只有内容真的显示不全时,悬停才提示完整内容。
 * 截断样式由调用方通过 className 给出(如 "truncate"、"line-clamp-2")。
 */
export function TruncateText({ children, full, as = 'div', className }: TruncateTextProps) {
  const ref = useRef<HTMLElement>(null)
  const [open, setOpen] = useState(false)
  const Tag = as as ElementType
  const onOpenChange = (next: boolean) => {
    const el = ref.current
    // 宽或高溢出才算被截断(line-clamp 是纵向溢出);留 1px 容差避免小数像素误判
    setOpen(next && !!el && (el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 1))
  }
  return (
    <Tooltip content={full ?? children} open={open} onOpenChange={onOpenChange}>
      <Tag ref={ref} className={className}>
        {children}
      </Tag>
    </Tooltip>
  )
}
