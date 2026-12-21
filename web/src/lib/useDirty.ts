import { useRef } from 'react'

/**
 * 对话框是否有未保存的修改:打开瞬间的表单内容作为基准,之后与之比较。
 * 只是打开查看、没有改动时返回 false,关闭不会提示。
 */
export function useDirty(value: unknown, open: boolean): boolean {
  const base = useRef('')
  const was = useRef(false)
  const cur = JSON.stringify(value)
  if (open && !was.current) base.current = cur
  was.current = open
  return open && cur !== base.current
}
