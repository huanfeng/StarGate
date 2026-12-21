import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, Gauge, Pencil, Plus, ShieldAlert, Square, Trash2, Upload, Zap } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '../../shared/ui/badge'
import { Button } from '../../shared/ui/button'
import { Card } from '../../shared/ui/card'
import { useConfirm } from '../../shared/ui/confirm'
import { Dialog } from '../../shared/ui/dialog'
import { Input, Textarea } from '../../shared/ui/input'
import { Select } from '../../shared/ui/select'
import { Tooltip } from '../../shared/ui/tooltip'
import { cn } from '../../shared/lib/cn'
import { api, TEST_KINDS, testSortKey, testView, type Job, type MutateResp, type NodeItem, type SubItem, type TestKind } from '../../lib/api'
import { notifySaved, onError } from '../../lib/notify'
import { NodeFormDialog } from './NodeFormDialog'

type Sort = 'default' | 'test' | 'name'

const KIND_KEY = 'pgm-test-kind'

/** 节点测试任务:启动、轮询进度,完成后刷新节点列表 */
function useNodeTest(onFinish: () => void) {
  const qc = useQueryClient()
  const job = useQuery({
    queryKey: ['nodetest'],
    queryFn: () => api<Job | { running: false }>('/api/nodes/test'),
    refetchInterval: (q) => (q.state.data?.running ? 700 : false),
  })
  const running = !!job.data?.running
  const wasRunning = useRef(false)
  useEffect(() => {
    if (running) {
      const t = setInterval(() => qc.invalidateQueries({ queryKey: ['nodes'] }), 1200)
      return () => clearInterval(t)
    }
  }, [running, qc])
  useEffect(() => {
    const j = job.data
    if (wasRunning.current && j && !j.running && 'label' in j) {
      if (j.error) toast.error(`${j.label}失败: ${j.error}`)
      else toast.success(`${j.label}完成: ${j.message ?? ''}`)
      onFinish()
    }
    wasRunning.current = running
  }, [job.data, running, onFinish])
  const start = useMutation({
    mutationFn: (v: { kind: TestKind; ids?: string[] }) => api<Job>('/api/nodes/test', { method: 'POST', body: v }),
    onSuccess: (j) => {
      qc.setQueryData(['nodetest'], j)
      qc.invalidateQueries({ queryKey: ['nodes'] })
    },
    onError,
  })
  const cancel = useMutation({
    mutationFn: () => api('/api/nodes/test/cancel', { method: 'POST' }),
    onSettled: () => qc.invalidateQueries({ queryKey: ['nodetest'] }),
  })
  return { job: running ? (job.data as Job) : null, running: running || start.isPending, start, cancel }
}

export function NodesTab() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const [q, setQ] = useState('')
  const [subFilter, setSubFilter] = useState('all')
  const [sort, setSort] = useState<Sort>('default')
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [importOpen, setImportOpen] = useState(false)
  const [text, setText] = useState('')
  const [edit, setEdit] = useState<{ open: boolean; id?: string }>({ open: false })
  const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<NodeItem[]>('/api/nodes') })
  const subs = useQuery({ queryKey: ['subs'], queryFn: () => api<SubItem[]>('/api/subscriptions') })
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['nodes'] })
    qc.invalidateQueries({ queryKey: ['status'] })
    qc.invalidateQueries({ queryKey: ['groups'] })
  }
  const select = useMutation({
    mutationFn: (id: string) => api<MutateResp>(`/api/nodes/${id}/select`, { method: 'POST' }),
    onSuccess: (r) => notifySaved(r, '已设为全局节点'),
    onError,
    onSettled: refresh,
  })
  const del = useMutation({
    mutationFn: (ids: string[]) => api<{ deleted: number; kept: number }>('/api/nodes/delete', { method: 'POST', body: { ids } }),
    onSuccess: (r) => {
      toast.success(`已删除 ${r.deleted} 个节点${r.kept ? `,${r.kept} 个正在使用的节点已保留` : ''}`)
      setPicked(new Set())
    },
    onError,
    onSettled: refresh,
  })
  const [kind, setKindState] = useState<TestKind>(() => (localStorage.getItem(KIND_KEY) as TestKind) || 'real')
  const setKind = (k: TestKind) => {
    setKindState(k)
    localStorage.setItem(KIND_KEY, k)
  }
  const test = useNodeTest(refresh)
  const kindInfo = TEST_KINDS.find((k) => k.kind === kind) ?? TEST_KINDS[0]
  const imp = useMutation({
    mutationFn: () =>
      api<{ added: number; duplicate: number; skipped: number; skipped_reasons: string[] }>('/api/nodes/import', { method: 'POST', body: { text } }),
    onSuccess: (r) => {
      toast.success(`导入 ${r.added} 个节点${r.duplicate ? `,${r.duplicate} 个已存在` : ''}${r.skipped ? `,跳过 ${r.skipped} 个不支持的` : ''}`)
      if (r.skipped_reasons.length) toast.message(`跳过原因: ${r.skipped_reasons.join(';')}`)
      setImportOpen(false)
      setText('')
    },
    onError,
    onSettled: refresh,
  })
  const copyLink = async (id: string) => {
    try {
      const r = await api<{ link: string }>(`/api/nodes/${id}/link`)
      await navigator.clipboard.writeText(r.link)
      toast.success('分享链接已复制')
    } catch (e) {
      toast.error(e instanceof Error ? e.message : '复制失败(需要 HTTPS 或 localhost 才能写剪贴板)')
    }
  }

  const subName = useMemo(() => Object.fromEntries((subs.data ?? []).map((s) => [s.id, s.name])), [subs.data])
  const list = useMemo(() => {
    const k = q.trim().toLowerCase()
    const out = (nodes.data ?? []).filter((n) => {
      if (subFilter === 'manual' && n.subscription_id) return false
      if (subFilter !== 'all' && subFilter !== 'manual' && n.subscription_id !== subFilter) return false
      return !k || `${n.name} ${n.address} ${n.protocol}`.toLowerCase().includes(k)
    })
    if (sort === 'name') out.sort((a, b) => a.name.localeCompare(b.name, 'zh'))
    if (sort === 'test') out.sort((a, b) => testSortKey(kind, a.tests[kind]) - testSortKey(kind, b.tests[kind]))
    return out
  }, [nodes.data, q, subFilter, sort, kind])
  const visibleIds = list.map((n) => n.id)
  const allPicked = visibleIds.length > 0 && visibleIds.every((id) => picked.has(id))
  const toggle = (id: string) =>
    setPicked((s) => {
      const n = new Set(s)
      if (n.has(id)) n.delete(id)
      else n.add(id)
      return n
    })
  const scope = picked.size ? [...picked] : undefined
  const subOptions = [
    { value: 'all', label: '全部来源' },
    { value: 'manual', label: '手动添加' },
    ...(subs.data ?? []).map((s) => ({ value: s.id, label: s.name })),
  ]

  return (
    <div className="grid gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <Input className="w-full sm:max-w-56" placeholder="搜索名称/地址/协议" aria-label="搜索节点" value={q} onChange={(e) => setQ(e.target.value)} />
        <Select className="w-36" value={subFilter} onValueChange={setSubFilter} options={subOptions} />
        <Select
          className="w-32"
          value={sort}
          onValueChange={(v) => setSort(v as Sort)}
          options={[
            { value: 'default', label: '默认排序' },
            { value: 'test', label: `按${kindInfo.label}` },
            { value: 'name', label: '按名称' },
          ]}
        />
        <div className="ml-auto flex flex-wrap gap-2">
          <Button size="sm" onClick={() => setEdit({ open: true })}>
            <Plus className="size-4" /> 手动添加
          </Button>
          <Button size="sm" variant="primary" onClick={() => setImportOpen(true)}>
            <Upload className="size-4" /> 导入链接
          </Button>
        </div>
      </div>
      <Card className="flex flex-wrap items-center gap-2 px-3 py-2.5">
        <Gauge className="size-4 shrink-0 text-muted" />
        <span className="text-sm text-muted">测速方式</span>
        <Select
          className="w-40"
          value={kind}
          onValueChange={(v) => setKind(v as TestKind)}
          options={TEST_KINDS.map((k) => ({ value: k.kind, label: k.label, hint: k.hint }))}
        />
        {test.job ? (
          <div className="flex min-w-[12rem] flex-1 items-center gap-2">
            <div className="h-1.5 min-w-16 flex-1 overflow-hidden rounded-full bg-surface-2">
              <div className="h-full bg-accent transition-[width]" style={{ width: `${test.job.total ? (test.job.done / test.job.total) * 100 : 0}%` }} />
            </div>
            <span className="shrink-0 text-xs tabular-nums text-muted">
              {test.job.label} {test.job.done}/{test.job.total}
            </span>
            <Button size="sm" variant="ghost" loading={test.cancel.isPending} onClick={() => test.cancel.mutate()}>
              <Square className="size-3.5" /> 停止
            </Button>
          </div>
        ) : (
          <>
            <span className="hidden min-w-0 flex-1 truncate text-xs text-muted lg:block">{kindInfo.hint}</span>
            <Button
              size="sm"
              className="ml-auto"
              loading={test.start.isPending}
              disabled={test.running || !list.length}
              onClick={() => test.start.mutate({ kind, ids: scope ?? visibleIds })}
            >
              <Zap className="size-4" /> {scope ? `测试选中 (${scope.length})` : `测试${list.length < (nodes.data?.length ?? 0) ? '筛选结果' : '全部'}`}
            </Button>
          </>
        )}
      </Card>
      {list.length > 0 && (
        <div className="flex flex-wrap items-center gap-3 px-1 text-sm text-muted">
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              className="size-4 accent-[var(--accent)]"
              checked={allPicked}
              onChange={() => setPicked(allPicked ? new Set() : new Set(visibleIds))}
            />
            全选 ({list.length})
          </label>
          {picked.size > 0 && (
            <>
              <span>已选 {picked.size} 个</span>
              <Button
                size="sm"
                variant="ghost"
                onClick={async () => {
                  if (await ask({ title: '删除节点', body: `删除选中的 ${picked.size} 个节点?正在使用的节点会保留。`, danger: true, confirmLabel: '删除' }))
                    del.mutate([...picked])
                }}
              >
                <Trash2 className="size-4" /> 删除所选
              </Button>
              <Button size="sm" variant="ghost" onClick={() => setPicked(new Set())}>
                取消选择
              </Button>
            </>
          )}
        </div>
      )}
      {list.length === 0 && (
        <Card className="p-8 text-center text-sm text-muted">{nodes.isLoading ? '加载中…' : '暂无节点。添加订阅、粘贴分享链接或手动添加。'}</Card>
      )}
      <div className="grid gap-2">
        {list.map((n) => (
          <Card key={n.id} className={cn('flex flex-wrap items-center gap-3 px-4 py-2', n.active && 'ring-2 ring-accent')}>
            <input
              type="checkbox"
              aria-label={`选择 ${n.name}`}
              className="size-4 accent-[var(--accent)]"
              checked={picked.has(n.id)}
              onChange={() => toggle(n.id)}
            />
            <div className="min-w-[13rem] flex-1">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <Badge tone={n.subscription_id ? 'accent' : 'neutral'}>{n.subscription_id ? (subName[n.subscription_id] ?? '订阅') : '手动'}</Badge>
                <span className="break-all font-medium">{n.name}</span>
                {n.active && <Badge tone="success">全局节点</Badge>}
                {n.stale && <Badge tone="warning">已失效</Badge>}
                {n.needs_pin && (
                  <Tooltip content="该节点要求跳过证书验证,新版 Xray 已不支持。若服务器证书不是公开签发的,需要在编辑中填写证书指纹。">
                    <span>
                      <Badge tone="warning">
                        <ShieldAlert className="size-3" /> 需证书指纹
                      </Badge>
                    </span>
                  </Tooltip>
                )}
              </div>
              <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
                <Badge>{n.protocol}</Badge>
                <span>
                  {n.transport || 'tcp'} / {n.security}
                </span>
                <span className="break-all">
                  {n.address}:{n.port}
                </span>
              </div>
            </div>
            <TestBadges n={n} current={kind} />
            <div className="flex gap-1">
              <Button
                size="icon"
                variant="ghost"
                aria-label={`${kindInfo.label}:${n.name}`}
                tooltip={`测试该节点:${kindInfo.label}`}
                disabled={test.running}
                onClick={() => test.start.mutate({ kind, ids: [n.id] })}
              >
                <Zap className="size-4" />
              </Button>
              <Button
                size="sm"
                variant={n.active ? 'ghost' : 'soft'}
                disabled={n.active || n.stale}
                loading={select.isPending && select.variables === n.id}
                onClick={() => select.mutate(n.id)}
              >
                <Check className="size-4" /> {n.active ? '使用中' : '设为全局'}
              </Button>
              <Button size="icon" variant="ghost" aria-label="编辑节点" tooltip="编辑" onClick={() => setEdit({ open: true, id: n.id })}>
                <Pencil className="size-4" />
              </Button>
              <Button size="icon" variant="ghost" aria-label="复制分享链接" tooltip="复制分享链接" onClick={() => copyLink(n.id)}>
                <Copy className="size-4" />
              </Button>
              <Button
                size="icon"
                variant="ghost"
                aria-label="删除节点"
                tooltip={n.active ? '正在使用,不能删除' : '删除'}
                disabled={n.active}
                onClick={async () => {
                  if (await ask({ title: '删除节点', body: `确定删除「${n.name}」?`, danger: true, confirmLabel: '删除' })) del.mutate([n.id])
                }}
              >
                <Trash2 className="size-4" />
              </Button>
            </div>
          </Card>
        ))}
      </div>
      <Dialog
        open={importOpen}
        onOpenChange={setImportOpen}
        title="导入节点"
        description="每行一个分享链接(vless / vmess / trojan / ss / hysteria2 / socks / http),也可粘贴 Base64 订阅内容。"
        dirty={text.trim() !== ''}
        busy={imp.isPending}
        footer={
          <Button variant="primary" loading={imp.isPending} disabled={!text.trim()} onClick={() => imp.mutate()}>
            导入
          </Button>
        }
      >
        <Textarea rows={8} value={text} onChange={(e) => setText(e.target.value)} placeholder="vless://…" aria-label="节点链接" />
      </Dialog>
      <NodeFormDialog open={edit.open} id={edit.id} onOpenChange={(open) => setEdit((e) => ({ ...e, open }))} />
      {confirmNode}
    </div>
  )
}

/** 各项测试结果(放在行的右侧,当前测速方式排最前);错误只显示「失败」,完整信息在悬停提示里 */
function TestBadges({ n, current }: { n: NodeItem; current: TestKind }) {
  const kinds = [current, ...TEST_KINDS.map((k) => k.kind).filter((k) => k !== current)]
  const shown = kinds.filter((k) => n.tests[k] || k === current)
  return (
    <div className="flex flex-wrap items-center justify-end gap-1.5">
      {shown.map((k) => {
        const info = TEST_KINDS.find((x) => x.kind === k)!
        const r = n.tests[k]
        const v = testView(k, r)
        const when = r?.at ? new Date(r.at * 1000).toLocaleString() : '未测试'
        return (
          <Tooltip
            key={k}
            content={
              <span className="block max-w-sm break-all leading-relaxed">
                {info.label} · {when}
                {r?.error && (
                  <>
                    <br />
                    {r.error}
                  </>
                )}
              </span>
            }
          >
            <span>
              <Badge tone={r ? v.tone : 'neutral'} className={cn('tabular-nums', k !== current && 'opacity-80')}>
                <span className="opacity-70">{info.short}</span> {r ? (r.error ? '失败' : v.text) : '未测'}
              </Badge>
            </span>
          </Tooltip>
        )
      })}
    </div>
  )
}
