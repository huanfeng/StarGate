import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, RotateCcw } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '../shared/ui/badge'
import { Button } from '../shared/ui/button'
import { Card } from '../shared/ui/card'
import { useConfirm } from '../shared/ui/confirm'
import { TopBar } from '../shared/TopBar'
import { Segmented } from '../components/Segmented'
import { api, formatBytes, type TrafficData } from '../lib/api'
import { onError } from '../lib/notify'

const PERIODS = [
  { value: '1', label: '今日' },
  { value: '7', label: '近 7 天' },
  { value: '30', label: '近 30 天' },
  { value: '0', label: '全部' },
] as const

function Total({ label, up, down }: { label: string; up: number; down: number }) {
  return (
    <Card className="p-4">
      <div className="text-sm text-muted">{label}</div>
      <div className="mt-2 flex flex-wrap gap-x-6 gap-y-1 tabular-nums">
        <span className="flex items-center gap-1 text-lg font-semibold">
          <ArrowUp className="size-4 text-accent" />
          {formatBytes(up)}
        </span>
        <span className="flex items-center gap-1 text-lg font-semibold">
          <ArrowDown className="size-4 text-success" />
          {formatBytes(down)}
        </span>
      </div>
    </Card>
  )
}

export default function Traffic() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const [days, setDays] = useState<string>('7')
  const q = useQuery({ queryKey: ['traffic', days], queryFn: () => api<TrafficData>(`/api/traffic?days=${days}`), refetchInterval: 10000 })
  const reset = useMutation({
    mutationFn: (tag: string) => api('/api/traffic/reset', { method: 'POST', body: { tag } }),
    onSuccess: () => toast.success('已重置'),
    onError,
    onSettled: () => qc.invalidateQueries({ queryKey: ['traffic'] }),
  })
  const items = [...(q.data?.items ?? [])].sort(
    (a, b) => b.up + b.down - (a.up + a.down) || (a.name ?? '').localeCompare(b.name ?? '') || a.tag.localeCompare(b.tag),
  )
  const nodes = items.filter((x) => x.kind === 'node')
  const direct = items.find((x) => x.kind === 'direct')
  const proxyUp = nodes.reduce((s, x) => s + x.up, 0)
  const proxyDown = nodes.reduce((s, x) => s + x.down, 0)
  const daily = [...(q.data?.daily ?? [])].reverse()
  const confirmReset = async (tag: string, name: string) => {
    if (
      await ask({
        title: '重置流量统计',
        body: tag === 'all' ? '清空所有节点和直连的累计流量?此操作不可恢复。' : `清空「${name}」的累计流量?此操作不可恢复。`,
        danger: true,
        confirmLabel: '重置',
      })
    )
      reset.mutate(tag)
  }
  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-4 p-4 md:p-6">
      <TopBar
        title="流量统计"
        desc="按节点累计的上下行流量,按天保存(保留一年),重启后仍在。重置是立即生效的操作,不需要保存。"
        actions={
          <Button size="sm" variant="ghost" onClick={() => confirmReset('all', '')} disabled={reset.isPending}>
            <RotateCcw className="size-4" /> 全部重置
          </Button>
        }
      />
      <Segmented value={days} onChange={setDays} options={PERIODS.map((p) => [p.value, p.label] as const)} />
      {q.data?.reset && <p className="text-xs text-muted">上次全部重置:{new Date(q.data.reset).toLocaleString()}</p>}
      <div className="grid gap-3 sm:grid-cols-2">
        <Total label="代理(所有节点)" up={proxyUp} down={proxyDown} />
        <Total label="直连" up={direct?.up ?? 0} down={direct?.down ?? 0} />
      </div>
      <Card className="overflow-hidden">
        <div className="border-b border-border px-4 py-2 text-sm font-medium">各节点</div>
        {nodes.length === 0 && <div className="p-6 text-center text-sm text-muted">{q.isLoading ? '加载中…' : '这个时间段内没有流量记录'}</div>}
        {nodes.map((x) => (
          <div key={x.tag} className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-2 text-sm last:border-b-0">
            <span className="flex min-w-[10rem] flex-1 flex-wrap items-center gap-x-2 gap-y-0.5 font-medium">
              {x.sub && <Badge tone="accent">{x.sub}</Badge>}
              <span className="break-all">{x.name}</span>
            </span>
            <span className="w-28 tabular-nums text-muted">↑ {formatBytes(x.up)}</span>
            <span className="w-28 tabular-nums text-muted">↓ {formatBytes(x.down)}</span>
            <Badge>{formatBytes(x.up + x.down)}</Badge>
            <Button size="icon" variant="ghost" aria-label="重置此节点" tooltip="重置此节点" onClick={() => confirmReset(x.tag, x.name)}>
              <RotateCcw className="size-4" />
            </Button>
          </div>
        ))}
      </Card>
      <Card className="overflow-hidden">
        <div className="border-b border-border px-4 py-2 text-sm font-medium">每日</div>
        {daily.length === 0 && <div className="p-6 text-center text-sm text-muted">暂无数据</div>}
        {daily.map((d) => (
          <div key={d.date} className="flex flex-wrap items-center gap-x-6 gap-y-1 border-b border-border px-4 py-2 text-sm tabular-nums last:border-b-0">
            <span className="w-28 text-muted">{d.date}</span>
            <span className="w-52">
              代理 ↑ {formatBytes(d.proxy_up)} ↓ {formatBytes(d.proxy_down)}
            </span>
            <span className="text-muted">
              直连 ↑ {formatBytes(d.direct_up)} ↓ {formatBytes(d.direct_down)}
            </span>
          </div>
        ))}
      </Card>
      {confirmNode}
    </div>
  )
}
