import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, Check, Pencil, Plus, RefreshCw, Trash2, X } from 'lucide-react'
import { useMemo, useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '../../shared/ui/badge'
import { Button } from '../../shared/ui/button'
import { Card } from '../../shared/ui/card'
import { useConfirm } from '../../shared/ui/confirm'
import { Dialog } from '../../shared/ui/dialog'
import { Input } from '../../shared/ui/input'
import { Field } from '../../shared/ui/label'
import { Select } from '../../shared/ui/select'
import { RichSelect } from '../../components/RichSelect'
import { Switch } from '../../shared/ui/switch'
import { cn } from '../../shared/lib/cn'
import { api, type FailoverCheck, type FOEvent, type FOMember, type GroupItem, type MutateResp, type NodeItem } from '../../lib/api'
import { notifySaved, onError } from '../../lib/notify'
import { useNodeLabel, useNodeRich, useSubTag } from '../../lib/nodeLabel'
import { useDirty } from '../../lib/useDirty'

const STRATEGIES = [
  { value: 'failover', label: '故障转移', hint: '按列表顺序(从上到下)使用第一个可用节点;它不可用时自动切到下一个,恢复后可自动切回' },
  { value: 'leastPing', label: '延迟最低', hint: '定期探测,始终选延迟最低的可用节点' },
  { value: 'roundRobin', label: '负载均衡 · 轮询', hint: '连接依次分配给各节点' },
  { value: 'random', label: '负载均衡 · 随机', hint: '每个连接随机选一个节点' },
]
const strategyLabel = (s: string) => STRATEGIES.find((x) => x.value === s)?.label ?? s

type Form = { name: string; strategy: string; filter: string; nodes: string[]; check: FailoverCheck }
const emptyForm: Form = { name: '', strategy: 'failover', filter: '', nodes: [], check: {} }

const num = (v: string) => (v.trim() === '' ? undefined : Math.max(0, Math.floor(Number(v)) || 0))

function ago(ms?: number) {
  if (!ms) return ''
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 60) return `${s} 秒前`
  if (s < 3600) return `${Math.round(s / 60)} 分钟前`
  return `${Math.round(s / 3600)} 小时前`
}

function Health({ m }: { m: FOMember }) {
  if (!m.known) return <Badge>未检测</Badge>
  return m.ok ? <Badge tone="success">{m.ms} ms</Badge> : <Badge tone="danger">{m.error || '不通'}</Badge>
}

export function GroupsTab() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const groups = useQuery({ queryKey: ['groups'], queryFn: () => api<GroupItem[]>('/api/groups'), refetchInterval: 10000 })
  const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<NodeItem[]>('/api/nodes') })
  const events = useQuery({ queryKey: ['failover'], queryFn: () => api<{ events: FOEvent[] }>('/api/failover'), refetchInterval: 10000 })
  const nl = useNodeLabel()
  const rich = useNodeRich()
  const subTag = useSubTag()
  const [dlg, setDlg] = useState<{ open: boolean; id?: string }>({ open: false })
  const [form, setForm] = useState<Form>(emptyForm)
  const dirty = useDirty(form, dlg.open)
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['groups'] })
    qc.invalidateQueries({ queryKey: ['status'] })
    qc.invalidateQueries({ queryKey: ['nodes'] })
    qc.invalidateQueries({ queryKey: ['failover'] })
  }
  const save = useMutation({
    mutationFn: () => {
      const body = { ...form, check: form.strategy === 'failover' ? form.check : undefined }
      return dlg.id ? api<MutateResp>(`/api/groups/${dlg.id}`, { method: 'PUT', body }) : api<MutateResp>('/api/groups', { method: 'POST', body })
    },
    onSuccess: (r) => {
      notifySaved(r, '节点组已保存')
      setDlg({ open: false })
    },
    onError,
    onSettled: refresh,
  })
  const use = useMutation({
    mutationFn: (id: string) => api<MutateResp>(`/api/groups/${id}/select`, { method: 'POST' }),
    onSuccess: (r) => notifySaved(r, '已将节点组设为全局出口'),
    onError,
    onSettled: refresh,
  })
  const del = useMutation({
    mutationFn: (id: string) => api(`/api/groups/${id}`, { method: 'DELETE' }),
    onSuccess: () => toast.success('已删除'),
    onError,
    onSettled: refresh,
  })
  const checkNow = useMutation({
    mutationFn: (id: string) => api(`/api/groups/${id}/check`, { method: 'POST' }),
    onSuccess: () => {
      toast.success('已开始检测')
      setTimeout(refresh, 4000)
    },
    onError,
  })
  const switchTo = useMutation({
    mutationFn: (v: { id: string; node: string }) => api(`/api/groups/${v.id}/switch`, { method: 'POST', body: { node: v.node } }),
    onSuccess: () => toast.success('已切换'),
    onError,
    onSettled: refresh,
  })

  const byID = useMemo(() => new Map((nodes.data ?? []).map((n) => [n.id, n])), [nodes.data])
  const addable = (nodes.data ?? []).filter((n) => !n.stale && !form.nodes.includes(n.id))
  const move = (i: number, d: number) => {
    const next = [...form.nodes]
    ;[next[i], next[i + d]] = [next[i + d], next[i]]
    setForm({ ...form, nodes: next })
  }
  const filterError = (() => {
    try {
      if (form.filter.trim()) new RegExp(form.filter)
      return ''
    } catch {
      return '正则表达式无效'
    }
  })()
  const isFO = form.strategy === 'failover'
  const setCheck = (p: Partial<FailoverCheck>) => setForm({ ...form, check: { ...form.check, ...p } })

  return (
    <div className="grid gap-3">
      <div className="flex items-center justify-between gap-2">
        <p className="text-sm text-muted">节点组和节点一样可以作为出口:全局出口、分流规则、代理入站都能选择它。策略支持故障转移、延迟最低和负载均衡。</p>
        <Button
          size="sm"
          variant="primary"
          onClick={() => {
            setForm(emptyForm)
            setDlg({ open: true })
          }}
        >
          <Plus className="size-4" /> 新建节点组
        </Button>
      </div>
      {(groups.data ?? []).length === 0 && (
        <Card className="p-8 text-center text-sm text-muted">
          {groups.isLoading ? '加载中…' : '还没有节点组。例如建一个「故障转移」组,把常用节点按优先级加进去。'}
        </Card>
      )}
      {(groups.data ?? []).map((g) => {
        const fo = g.failover
        return (
          <Card key={g.id} className={cn('grid gap-3 px-4 py-3', g.active && 'ring-2 ring-accent')}>
            <div className="flex flex-wrap items-center gap-3">
              <div className="min-w-[13rem] flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{g.name}</span>
                  {g.active && <Badge tone="success">全局出口</Badge>}
                  <Badge tone={g.strategy === 'failover' ? 'accent' : 'neutral'}>{strategyLabel(g.strategy)}</Badge>
                  <Badge>{g.members.length} 个节点</Badge>
                  {g.filter && <Badge>匹配: {g.filter}</Badge>}
                  {fo?.down && <Badge tone="danger">全部不可用</Badge>}
                </div>
                {g.error && <div className="mt-1 text-xs text-danger">{g.error}</div>}
              </div>
              <div className="flex gap-1">
                {fo && (
                  <Button size="sm" variant="ghost" loading={checkNow.isPending && checkNow.variables === g.id} onClick={() => checkNow.mutate(g.id)}>
                    <RefreshCw className="size-4" /> 立即检测
                  </Button>
                )}
                <Button
                  size="sm"
                  variant={g.active ? 'ghost' : 'soft'}
                  disabled={g.active || g.members.length === 0}
                  loading={use.isPending && use.variables === g.id}
                  onClick={() => use.mutate(g.id)}
                >
                  <Check className="size-4" /> {g.active ? '使用中' : '设为全局'}
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label="编辑节点组"
                  tooltip="编辑"
                  onClick={() => {
                    setForm({ name: g.name, strategy: g.strategy, filter: g.filter ?? '', nodes: g.nodes ?? [], check: g.check ?? {} })
                    setDlg({ open: true, id: g.id })
                  }}
                >
                  <Pencil className="size-4" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label="删除节点组"
                  tooltip={g.active ? '正在使用,不能删除' : '删除'}
                  disabled={g.active}
                  onClick={async () => {
                    if (await ask({ title: '删除节点组', body: `确定删除「${g.name}」?`, danger: true, confirmLabel: '删除' })) del.mutate(g.id)
                  }}
                >
                  <Trash2 className="size-4" />
                </Button>
              </div>
            </div>
            {g.members.length > 0 && (
              <ol className="grid gap-1">
                {g.members.map((m, i) => {
                  const live = fo?.members.find((x) => x.node_id === m.id)
                  const current = g.selected === m.id
                  const tag = subTag(m)
                  return (
                    <li
                      key={m.id}
                      className={cn(
                        'flex flex-wrap items-center gap-2 rounded-lg border border-border px-2.5 py-1.5 text-sm',
                        current && 'border-accent bg-accent-soft',
                      )}
                    >
                      {g.strategy === 'failover' && <span className="w-5 text-center text-xs text-muted tabular-nums">{i + 1}</span>}
                      {current && <Check className="size-3.5 text-accent" />}
                      <span className="min-w-0 break-all font-medium">{m.name}</span>
                      {tag && <Badge tone={m.subscription_id ? 'accent' : 'neutral'}>{tag}</Badge>}
                      <span className="text-xs text-muted">
                        {m.address}:{m.port}
                      </span>
                      <span className="ml-auto flex items-center gap-2">
                        {live && (
                          <>
                            <Health m={live} />
                            {live.at ? <span className="text-xs text-muted">{ago(live.at)}</span> : null}
                            {!current && (
                              <Button size="sm" variant="ghost" onClick={() => switchTo.mutate({ id: g.id, node: m.id })}>
                                切到此节点
                              </Button>
                            )}
                          </>
                        )}
                        {current && <Badge tone="success">当前使用</Badge>}
                      </span>
                    </li>
                  )
                })}
              </ol>
            )}
            {fo && (
              <p className="text-xs text-muted">
                每 {fo.check.interval} 秒检测当前节点,连续 {fo.check.fails} 次失败后切换;
                {fo.check.no_failback ? '不自动切回' : `优先节点恢复后自动切回(冷却 ${fo.check.cooldown} 秒)`}。{fo.since ? ` 上次切换:${ago(fo.since)}。` : ''}
              </p>
            )}
            {g.strategy === 'failover' && !fo && g.members.length > 0 && (
              <p className="text-xs text-muted">故障转移在组被使用(全局出口、规则或入站选择它)并应用配置后开始检测。</p>
            )}
          </Card>
        )
      })}
      {(events.data?.events ?? []).length > 0 && (
        <Card className="p-4">
          <h3 className="mb-2 text-sm font-semibold">最近的切换</h3>
          <ul className="grid gap-1 text-xs">
            {events.data!.events.slice(0, 15).map((e) => (
              <li key={`${e.t}-${e.group_id}`} className="flex flex-wrap gap-x-2">
                <span className="text-muted tabular-nums">{new Date(e.t).toLocaleString()}</span>
                <span className="font-medium">{e.group}</span>
                <span className="break-all">
                  {e.from} → {e.to}
                </span>
                <span className="text-muted">({e.reason})</span>
              </li>
            ))}
          </ul>
        </Card>
      )}
      <Dialog
        open={dlg.open}
        onOpenChange={(open) => setDlg((d) => ({ ...d, open }))}
        title={dlg.id ? '编辑节点组' : '新建节点组'}
        dirty={dirty}
        busy={save.isPending}
        className="max-w-2xl"
        footer={
          <Button
            variant="primary"
            loading={save.isPending}
            disabled={!form.name.trim() || !!filterError || (form.nodes.length === 0 && !form.filter.trim())}
            onClick={() => save.mutate()}
          >
            保存
          </Button>
        }
      >
        <div className="grid gap-4">
          <div className="grid gap-4 md:grid-cols-2">
            <Field label="名称" required>
              <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="如 香港故障转移" />
            </Field>
            <Field label="策略">
              <Select value={form.strategy} onValueChange={(v) => setForm({ ...form, strategy: v })} options={STRATEGIES} />
            </Field>
          </div>

          <div className="grid gap-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[13px] font-medium">节点{isFO ? '(从上到下为优先级)' : ''}</span>
              <span className="text-xs text-muted">{form.nodes.length} 个</span>
            </div>
            {form.nodes.length > 0 && (
              <ol className="grid gap-1">
                {form.nodes.map((id, i) => {
                  const n = byID.get(id)
                  return (
                    <li key={id} className="flex items-center gap-2 rounded-lg border border-border px-2 py-1.5 text-sm">
                      <span className="w-5 shrink-0 text-center text-xs text-muted tabular-nums">{i + 1}</span>
                      <span className={cn('min-w-0 flex-1 break-all', !n && 'text-danger')}>{n ? rich(n, true) : '(节点已删除)'}</span>
                      {n && (
                        <span className="hidden text-xs text-muted sm:inline">
                          {n.address}:{n.port}
                        </span>
                      )}
                      <Button size="icon" variant="ghost" aria-label="上移" disabled={i === 0} onClick={() => move(i, -1)}>
                        <ArrowUp className="size-4" />
                      </Button>
                      <Button size="icon" variant="ghost" aria-label="下移" disabled={i === form.nodes.length - 1} onClick={() => move(i, 1)}>
                        <ArrowDown className="size-4" />
                      </Button>
                      <Button size="icon" variant="ghost" aria-label="移除" onClick={() => setForm({ ...form, nodes: form.nodes.filter((x) => x !== id) })}>
                        <X className="size-4" />
                      </Button>
                    </li>
                  )
                })}
              </ol>
            )}
            <RichSelect
              value=""
              placeholder={addable.length ? '＋ 添加节点…' : '没有可添加的节点'}
              disabled={addable.length === 0}
              onValueChange={(v) => v && setForm({ ...form, nodes: [...form.nodes, v] })}
              options={addable.map((n) => ({ value: n.id, label: rich(n, true), text: nl(n) }))}
            />
          </div>

          <Field
            label="按名称自动追加(正则,可选)"
            hint={filterError || '名称匹配的节点会自动追加在上面的节点之后,订阅更新后随之变化'}
            error={filterError || undefined}
          >
            <Input value={form.filter} onChange={(e) => setForm({ ...form, filter: e.target.value })} placeholder="如 香港|HK|Hong Kong" />
          </Field>

          {isFO && (
            <div className="grid gap-4 rounded-xl border border-border p-3">
              <div className="text-[13px] font-medium">故障检测(留空使用默认值)</div>
              <Field label="检测地址" hint="通过节点访问该地址,能打开即视为可用;默认使用测速设置里的连通性检测地址">
                <Input
                  value={form.check.url ?? ''}
                  onChange={(e) => setCheck({ url: e.target.value })}
                  placeholder="https://www.gstatic.com/generate_204"
                  spellCheck={false}
                />
              </Field>
              <div className="grid gap-4 sm:grid-cols-3">
                <Field label="检测间隔(秒)" hint="默认 30">
                  <Input type="number" min={5} value={form.check.interval ?? ''} onChange={(e) => setCheck({ interval: num(e.target.value) })} />
                </Field>
                <Field label="单次超时(秒)" hint="默认 8">
                  <Input type="number" min={2} value={form.check.timeout ?? ''} onChange={(e) => setCheck({ timeout: num(e.target.value) })} />
                </Field>
                <Field label="连续失败几次切换" hint="默认 3">
                  <Input type="number" min={1} value={form.check.fails ?? ''} onChange={(e) => setCheck({ fails: num(e.target.value) })} />
                </Field>
              </div>
              <div className="flex items-start gap-3">
                <Switch checked={!form.check.no_failback} onCheckedChange={(on) => setCheck({ no_failback: !on })} aria-label="自动切回" />
                <div className="text-sm">
                  <div>自动切回优先节点</div>
                  <p className="text-xs text-muted">排在前面的节点恢复后,连续通过检测并超过冷却时间,切回该节点。</p>
                </div>
              </div>
              {!form.check.no_failback && (
                <Field label="切回冷却(秒)" hint="默认 300;避免在两个节点之间来回切换" className="sm:max-w-48">
                  <Input type="number" min={0} value={form.check.cooldown ?? ''} onChange={(e) => setCheck({ cooldown: num(e.target.value) })} />
                </Field>
              )}
            </div>
          )}
        </div>
      </Dialog>
      {confirmNode}
    </div>
  )
}
