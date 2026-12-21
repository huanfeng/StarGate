import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Badge } from '../shared/ui/badge'
import { api, type NodeItem, type SubItem } from './api'

type N = Pick<NodeItem, 'id' | 'name' | 'subscription_id' | 'address' | 'port'> & { protocol?: string }

/**
 * 节点在界面里的显示:订阅名是前缀。
 * 能放徽章的地方(useNodeRich)用徽章;只能放文字的地方(useNodeLabel)写成「[订阅] 名称」。
 * 同订阅内重名的再追加「· 地址:端口」,保证唯一。选择器的 value 始终是节点 ID。
 */
function useNodeInfo() {
  const subs = useQuery({ queryKey: ['subs'], queryFn: () => api<SubItem[]>('/api/subscriptions'), staleTime: 30000 })
  const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<NodeItem[]>('/api/nodes') })
  const names = Object.fromEntries((subs.data ?? []).map((s) => [s.id, s.name]))
  const hasSubs = (subs.data ?? []).length > 0
  const tag = (n: Pick<NodeItem, 'subscription_id'>) => (n.subscription_id ? (names[n.subscription_id] ?? '订阅') : hasSubs ? '手动' : '')
  const key = (n: N) => `${tag(n)}\u0000${n.name}`
  const count = new Map<string, number>()
  for (const n of nodes.data ?? []) count.set(key(n), (count.get(key(n)) ?? 0) + 1)
  return {
    tag,
    dupAddr: (n: N) => ((count.get(key(n)) ?? 0) > 1 && n.address ? `${n.address}:${n.port}` : ''),
  }
}

/** 订阅标签(手动添加的标「手动」,仅在存在订阅时;否则为空) */
export function useSubTag() {
  return useNodeInfo().tag
}

/** 纯文本显示名:「[订阅] 名称」,重名时追加「· 地址:端口」 */
export function useNodeLabel() {
  const { tag, dupAddr } = useNodeInfo()
  return (n: N) => {
    const t = tag(n)
    const a = dupAddr(n)
    return `${t ? `[${t}] ` : ''}${n.name}${a ? ` · ${a}` : ''}`
  }
}

/** 富显示名:订阅名用徽章,重名时追加地址;protocol 为 true 时再加协议徽章(下拉选项用,免得再占一行) */
export function useNodeRich() {
  const { tag, dupAddr } = useNodeInfo()
  return (n: N, protocol = false): ReactNode => {
    const t = tag(n)
    const a = dupAddr(n)
    return (
      <span className="inline-flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
        {t && <Badge tone={n.subscription_id ? 'accent' : 'neutral'}>{t}</Badge>}
        {protocol && n.protocol && <Badge>{n.protocol}</Badge>}
        <span className="break-all">{n.name}</span>
        {a && <span className="text-xs text-muted">· {a}</span>}
      </span>
    )
  }
}

/** 节点选择器触发器:允许长名称换行显示完整(shared 的 Select 用) */
export const NODE_SELECT_CLASS = 'h-auto min-h-9 py-1.5 [&>span:first-child]:whitespace-normal [&>span:first-child]:break-all'
