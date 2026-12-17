import { toast } from 'sonner'
import { reloadNote, type MutateResp } from './api'

/** 修改类操作完成后的提示:重载失败时给出警告而不是成功 */
export function notifySaved(r: MutateResp | undefined, ok: string) {
  const n = reloadNote(r, ok)
  if (n.ok) toast.success(n.msg)
  else toast.warning(n.msg)
}

export const onError = (e: Error) => toast.error(e.message)
