import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, Pause, Play, Trash2 } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { Badge } from '../shared/ui/badge'
import { Button } from '../shared/ui/button'
import { Card } from '../shared/ui/card'
import { Input } from '../shared/ui/input'
import { Switch } from '../shared/ui/switch'
import { TopBar } from '../shared/TopBar'
import { Segmented } from '../components/Segmented'
import { api, type Conn, type ConnData } from '../lib/api'
import { onError } from '../lib/notify'

const MAX = 3000
type Kind = 'all' | 'proxy' | 'direct' | 'block'

const KIND_TONE = { node: 'accent', direct: 'success', block: 'danger', dns: 'neutral', other: 'neutral' } as const

function fmtTime(t: number) {
  const d = new Date(t)
  return d.toTimeString().slice(0, 8)
}

export default function Connections() {
  const qc = useQueryClient()
  const [items, setItems] = useState<Conn[]>([])
  const last = useRef(0)
  const [paused, setPaused] = useState(false)
  const [kind, setKind] = useState<Kind>('all')
  const [q, setQ] = useState('')
  const [hideSelf, setHideSelf] = useState(true)
  const [follow, setFollow] = useState(true)
  const box = useRef<HTMLDivElement>(null)

  const poll = useQuery({
    queryKey: ['connections'],
    queryFn: () => api<ConnData>(`/api/connections?since=${last.current}&limit=1000`),
    refetchInterval: paused ? false : 2000,
    gcTime: 0,
  })
  useEffect(() => {
    const d = poll.data
    if (!d) return
    if (d.last < last.current) {
      // 服务重启或日志被清空:从头开始
      last.current = 0
      setItems([])
    }
    if (d.items.length) setItems((prev) => [...prev, ...d.items].slice(-MAX))
    last.current = d.last
  }, [poll.data])

  const hasProc = useMemo(() => items.some((c) => c.proc), [items])

  const shown = useMemo(() => {
    const needle = q.trim().toLowerCase()
    return items.filter(
      (c) =>
        (!hideSelf || !c.self) &&
        (kind === 'all' || (kind === 'proxy' ? c.kind === 'node' : c.kind === kind)) &&
        (!needle || `${c.host} ${c.src} ${c.out} ${c.in} ${c.port} ${c.proc ?? ''}`.toLowerCase().includes(needle)),
    )
  }, [items, kind, q, hideSelf])

  const stats = useMemo(() => {
    const s = { node: 0, direct: 0, block: 0 }
    for (const c of items) if (!(hideSelf && c.self) && c.kind in s) s[c.kind as keyof typeof s]++
    const top = new Map<string, number>()
    for (const c of items) if (!(hideSelf && c.self) && c.kind !== 'dns') top.set(c.host, (top.get(c.host) ?? 0) + 1)
    return { ...s, top: [...top.entries()].sort((a, b) => b[1] - a[1]).slice(0, 6) }
  }, [items, hideSelf])

  useEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [shown, follow])

  const clear = async () => {
    try {
      await api('/api/connections', { method: 'DELETE' })
      last.current = 0
      setItems([])
      qc.removeQueries({ queryKey: ['connections'] })
    } catch (e) {
      onError(e as Error)
    }
  }
  const exportCsv = () => {
    const rows = shown.map((c) => [fmtTime(c.t), c.src, c.proc ?? '', c.net, c.host, c.port, c.proc ?? '', c.in, c.out, c.rule ? '规则' : '默认'].join(','))
    const blob = new Blob(['\ufeff时间,来源,协议,目标,端口,入站,出站,路由\n' + rows.join('\n')], { type: 'text/csv;charset=utf-8' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = 'pgm-connections.csv'
    a.click()
    URL.revokeObjectURL(a.href)
  }

  const disabled = poll.data && !poll.data.enabled
  return (
    <div className="mx-auto flex min-h-0 w-full max-w-6xl flex-1 flex-col gap-3 p-4 md:p-6">
      <TopBar
        title="连接"
        desc="Xray 接受的连接记录(来自访问日志)。Xray 没有「活动连接」接口,所以这里是最近的连接历史,不含时长与流量;仅保存在内存中,重启后清空。"
      />
      {disabled && (
        <Card className="p-4 text-sm text-muted">
          连接记录已关闭。可在{' '}
          <Link to="/settings" className="text-accent">
            设置
          </Link>{' '}
          中打开「记录连接」并应用配置。
        </Card>
      )}
      <div className="grid gap-3 md:grid-cols-4">
        <Card className="p-3">
          <div className="text-xs text-muted">经代理</div>
          <div className="text-xl font-semibold text-accent">{stats.node}</div>
        </Card>
        <Card className="p-3">
          <div className="text-xs text-muted">直连</div>
          <div className="text-xl font-semibold text-success">{stats.direct}</div>
        </Card>
        <Card className="p-3">
          <div className="text-xs text-muted">阻断</div>
          <div className="text-xl font-semibold text-danger">{stats.block}</div>
        </Card>
        <Card className="p-3">
          <div className="text-xs text-muted">访问最多</div>
          <div className="mt-0.5 truncate text-xs">{stats.top.length ? stats.top.map(([h, n]) => `${h}(${n})`).join('  ') : '—'}</div>
        </Card>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Segmented
          size="sm"
          value={kind}
          onChange={setKind}
          options={[
            ['all', '全部'],
            ['proxy', '代理'],
            ['direct', '直连'],
            ['block', '阻断'],
          ]}
        />
        <Input className="h-8 w-48 md:w-64" placeholder="搜索域名 / 来源 / 出口…" value={q} onChange={(e) => setQ(e.target.value)} />
        <label className="flex items-center gap-1.5 text-xs text-muted">
          <Switch checked={hideSelf} onCheckedChange={setHideSelf} aria-label="隐藏 PGM 内部连接" /> 隐藏 PGM 内部
        </label>
        <div className="ml-auto flex items-center gap-1.5">
          <span className="text-xs text-muted">
            {shown.length}/{items.length} 条
          </span>
          <Button size="sm" variant={paused ? 'soft' : 'secondary'} onClick={() => setPaused((p) => !p)}>
            {paused ? <Play className="size-4" /> : <Pause className="size-4" />}
            {paused ? '继续' : '暂停'}
          </Button>
          <Button size="sm" variant={follow ? 'soft' : 'secondary'} onClick={() => setFollow((f) => !f)}>
            {follow ? '自动滚动' : '停止滚动'}
          </Button>
          <Button size="sm" aria-label="导出 CSV" tooltip="导出当前显示的记录(CSV)" onClick={exportCsv} disabled={shown.length === 0}>
            <Download className="size-4" />
          </Button>
          <Button size="sm" aria-label="清空" tooltip="清空记录" onClick={clear}>
            <Trash2 className="size-4" />
          </Button>
        </div>
      </div>
      <Card className="min-h-[40vh] flex-1 overflow-hidden">
        <div ref={box} className="h-full overflow-auto text-xs" onWheel={() => setFollow(false)}>
          <table className="w-full min-w-[720px] border-collapse">
            <thead className="sticky top-0 bg-surface-2 text-left text-muted">
              <tr>
                <th className="px-3 py-2 font-medium">时间</th>
                <th className="px-3 py-2 font-medium">来源</th>
                {hasProc && <th className="px-3 py-2 font-medium">应用</th>}
                <th className="px-3 py-2 font-medium">目标</th>
                <th className="px-3 py-2 font-medium">入站</th>
                <th className="px-3 py-2 font-medium">出口</th>
                <th className="px-3 py-2 font-medium">路由</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((c) => (
                <tr key={c.id} className="border-t border-border/60 hover:bg-surface-hover">
                  <td className="whitespace-nowrap px-3 py-1.5 font-mono text-muted">{fmtTime(c.t)}</td>
                  <td className="whitespace-nowrap px-3 py-1.5 font-mono">{c.src}</td>
                  {hasProc && <td className="whitespace-nowrap px-3 py-1.5">{c.proc ?? ''}</td>}
                  <td className="px-3 py-1.5">
                    <span className="break-all font-mono">
                      {c.host}
                      {c.port ? `:${c.port}` : ''}
                    </span>
                    {c.net === 'udp' && <Badge className="ml-1.5">UDP</Badge>}
                  </td>
                  <td className="whitespace-nowrap px-3 py-1.5 text-muted">{c.in}</td>
                  <td className="px-3 py-1.5">
                    <Badge tone={KIND_TONE[c.kind]}>{c.out}</Badge>
                  </td>
                  <td className="whitespace-nowrap px-3 py-1.5 text-muted">{c.rule ? '命中规则' : '默认路由'}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {shown.length === 0 && (
            <p className="p-4 text-muted">{poll.data?.running === false ? '代理未运行' : items.length ? '没有符合筛选条件的连接' : '暂无连接记录'}</p>
          )}
        </div>
      </Card>
    </div>
  )
}
