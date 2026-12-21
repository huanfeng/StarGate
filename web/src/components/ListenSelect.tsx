import { useQuery } from '@tanstack/react-query'
import { ChevronDown, Plus } from 'lucide-react'
import { useState } from 'react'
import { Badge } from '../shared/ui/badge'
import { Button } from '../shared/ui/button'
import { Input } from '../shared/ui/input'
import { Popover } from '../shared/ui/popover'
import { inputClass } from '../shared/ui/input'
import { cn } from '../shared/lib/cn'
import { api } from '../lib/api'

interface NetAddr {
  addr: string
  iface: string
  kind: 'loopback' | 'lan' | 'other'
}

const KIND: Record<NetAddr['kind'], string> = { loopback: '本机', lan: '局域网', other: '其他' }
const isWild = (a: string) => a === '0.0.0.0' || a === '::'

/** 监听地址多选:本机各网卡的 IP + 全部地址,也可手动添加。选了具体地址就不能同时选「全部」。 */
export function ListenSelect({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  const q = useQuery({ queryKey: ['netaddrs'], queryFn: () => api<{ addrs: NetAddr[] }>('/api/netaddrs'), staleTime: 15000 })
  const [custom, setCustom] = useState('')
  const known = q.data?.addrs ?? []
  // 已保存但当前网卡上没有的地址也要能看到、能取消
  const extra = value.filter((a) => !isWild(a) && !known.some((k) => k.addr === a)).map((a) => ({ addr: a, iface: '当前不在本机', kind: 'other' as const }))
  const rows: NetAddr[] = [...known, ...extra]

  const toggle = (a: string) => {
    if (isWild(a)) {
      onChange(value.includes(a) ? ['127.0.0.1'] : [a])
      return
    }
    const rest = value.filter((x) => !isWild(x))
    const next = rest.includes(a) ? rest.filter((x) => x !== a) : [...rest, a]
    onChange(next.length ? next : ['127.0.0.1'])
  }
  const addCustom = () => {
    const a = custom.trim()
    if (a && !value.includes(a)) toggle(a)
    setCustom('')
  }
  const row = (a: string, label: string, badge?: string, hint?: string) => (
    <label key={a} className="flex cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 hover:bg-surface-hover">
      <input type="checkbox" className="size-4 accent-[var(--accent)]" checked={value.includes(a)} onChange={() => toggle(a)} />
      <span className="font-mono text-[13px]">{label}</span>
      {badge && <Badge>{badge}</Badge>}
      {hint && <span className="text-xs text-muted">{hint}</span>}
    </label>
  )

  return (
    <Popover
      side="bottom"
      align="start"
      className="flex max-h-[min(70vh,var(--radix-popover-content-available-height))] w-[min(26rem,calc(100vw-2rem))] flex-col"
      trigger={
        <button type="button" className={cn(inputClass, 'flex h-auto min-h-9 items-center justify-between gap-2 py-1.5 text-left')}>
          <span className="flex min-w-0 flex-wrap gap-1.5">
            {value.map((a) => (
              <Badge key={a} tone={a === '127.0.0.1' ? 'success' : isWild(a) ? 'warning' : 'accent'} className="font-mono">
                {a}
              </Badge>
            ))}
          </span>
          <ChevronDown className="size-4 shrink-0 text-muted" />
        </button>
      }
    >
      <div className="grid min-h-0 gap-1 overflow-y-auto">
        {row('0.0.0.0', '0.0.0.0', '全部 IPv4 地址', '包括局域网')}
        {rows.length === 0 && <p className="px-2 py-1 text-xs text-muted">{q.isLoading ? '读取本机地址…' : '没有读到本机地址,可手动添加'}</p>}
        {rows.map((a) => row(a.addr, a.addr, KIND[a.kind], a.iface))}
      </div>
      <div className="shrink-0">
        <div className="mt-2 flex items-center gap-2 border-t border-border pt-2">
          <Input
            className="h-8"
            placeholder="手动添加 IP,如 192.168.1.30"
            value={custom}
            spellCheck={false}
            onChange={(e) => setCustom(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && (e.preventDefault(), addCustom())}
          />
          <Button size="sm" variant="soft" onClick={addCustom} disabled={!custom.trim()}>
            <Plus className="size-4" /> 添加
          </Button>
        </div>
        <p className="mt-1 px-1 text-xs text-muted">代理入站默认没有认证:只想给局域网某个网段用时,选该网卡的地址,不要选 0.0.0.0。</p>
      </div>
    </Popover>
  )
}
