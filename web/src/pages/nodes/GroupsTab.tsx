import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Pencil, Plus, Trash2 } from 'lucide-react'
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
import { cn } from '../../shared/lib/cn'
import { api, testView, type GroupItem, type MutateResp, type NodeItem } from '../../lib/api'
import { notifySaved, onError } from '../../lib/notify'

const STRATEGIES = [
  { value: 'leastPing', label: '自动选择(最低延迟)', hint: '定期探测,选延迟最低的可用节点;节点失效时自动切换' },
  { value: 'roundRobin', label: '轮询', hint: '依次使用各节点' },
  { value: 'random', label: '随机', hint: '每个连接随机选择节点' },
]
const strategyLabel = (s: string) => STRATEGIES.find((x) => x.value === s)?.label ?? s

type Form = { name: string; strategy: string; filter: string; nodes: string[] }
const emptyForm: Form = { name: '', strategy: 'leastPing', filter: '', nodes: [] }

export function GroupsTab() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const groups = useQuery({ queryKey: ['groups'], queryFn: () => api<GroupItem[]>('/api/groups'), refetchInterval: 15000 })
  const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<NodeItem[]>('/api/nodes') })
  const [dlg, setDlg] = useState<{ open: boolean; id?: string }>({ open: false })
  const [form, setForm] = useState<Form>(emptyForm)
  const [nq, setNq] = useState('')
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['groups'] })
    qc.invalidateQueries({ queryKey: ['status'] })
    qc.invalidateQueries({ queryKey: ['nodes'] })
  }
  const save = useMutation({
    mutationFn: () =>
      dlg.id ? api<MutateResp>(`/api/groups/${dlg.id}`, { method: 'PUT', body: form }) : api<MutateResp>('/api/groups', { method: 'POST', body: form }),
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

  // 过滤表达式的实时预览
  const preview = useMemo(() => {
    let re: RegExp | null = null
    try {
      re = form.filter.trim() ? new RegExp(form.filter) : null
    } catch {
      return { error: '正则表达式无效', count: 0 }
    }
    const ids = new Set(form.nodes)
    for (const n of nodes.data ?? []) if (re && !n.stale && re.test(n.name)) ids.add(n.id)
    return { error: '', count: ids.size }
  }, [form.filter, form.nodes, nodes.data])
  const nodeList = (nodes.data ?? []).filter((n) => !nq.trim() || n.name.toLowerCase().includes(nq.trim().toLowerCase()))

  return (
    <div className="grid gap-3">
      <div className="flex items-center justify-between gap-2">
        <p className="text-sm text-muted">节点组用于负载均衡与故障转移:作为全局出口或分流规则的出口时,自动在组内节点间选择。</p>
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
        <Card className="p-8 text-center text-sm text-muted">{groups.isLoading ? '加载中…' : '还没有节点组。例如按「香港|HK」建一个自动选择组。'}</Card>
      )}
      {(groups.data ?? []).map((g) => (
        <Card key={g.id} className={cn('grid gap-3 px-4 py-3', g.active && 'ring-2 ring-accent')}>
          <div className="flex flex-wrap items-center gap-3">
            <div className="min-w-[13rem] flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{g.name}</span>
                {g.active && <Badge tone="success">全局出口</Badge>}
                <Badge>{strategyLabel(g.strategy)}</Badge>
                <Badge>{g.members.length} 个节点</Badge>
                {g.filter && <Badge>匹配: {g.filter}</Badge>}
              </div>
              {g.error && <div className="mt-1 text-xs text-danger">{g.error}</div>}
            </div>
            <div className="flex gap-1">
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
                  setForm({ name: g.name, strategy: g.strategy, filter: g.filter ?? '', nodes: g.nodes ?? [] })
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
            <div className="flex flex-wrap gap-1.5">
              {g.members.map((m) => (
                <span
                  key={m.id}
                  className={cn(
                    'inline-flex items-center gap-1.5 rounded-lg border border-border px-2 py-1 text-xs',
                    g.selected === m.id && 'border-accent bg-accent-soft text-accent',
                  )}
                >
                  {g.selected === m.id && <Check className="size-3" />}
                  <span className="max-w-40 truncate">{m.name}</span>
                  {(m.tests.real || m.tests.tcp) && (
                    <Badge tone={testView(m.tests.real ? 'real' : 'tcp', m.tests.real ?? m.tests.tcp).tone}>
                      {testView(m.tests.real ? 'real' : 'tcp', m.tests.real ?? m.tests.tcp).text}
                    </Badge>
                  )}
                </span>
              ))}
            </div>
          )}
        </Card>
      ))}
      <Dialog
        open={dlg.open}
        onOpenChange={(open) => setDlg((d) => ({ ...d, open }))}
        title={dlg.id ? '编辑节点组' : '新建节点组'}
        dirty={!!form.name}
        busy={save.isPending}
        className="max-w-2xl"
        footer={
          <Button
            variant="primary"
            loading={save.isPending}
            disabled={!form.name.trim() || !!preview.error || preview.count === 0}
            onClick={() => save.mutate()}
          >
            保存
          </Button>
        }
      >
        <div className="grid gap-4">
          <div className="grid gap-4 md:grid-cols-2">
            <Field label="名称" required>
              <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="如 香港自动" />
            </Field>
            <Field label="策略">
              <Select value={form.strategy} onValueChange={(v) => setForm({ ...form, strategy: v })} options={STRATEGIES} />
            </Field>
          </div>
          <Field
            label="按名称匹配(正则)"
            hint={preview.error || `订阅更新后自动包含新匹配的节点。当前共 ${preview.count} 个节点(含下方勾选)。`}
            error={preview.error || undefined}
          >
            <Input value={form.filter} onChange={(e) => setForm({ ...form, filter: e.target.value })} placeholder="如 香港|HK|Hong Kong" />
          </Field>
          <div className="grid gap-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[13px] font-medium">指定节点</span>
              <Input className="h-8 max-w-48" placeholder="搜索" aria-label="搜索节点" value={nq} onChange={(e) => setNq(e.target.value)} />
            </div>
            <div className="max-h-64 overflow-y-auto rounded-xl border border-border p-1">
              {nodeList.length === 0 && <p className="p-3 text-sm text-muted">没有节点</p>}
              {nodeList.map((n) => (
                <label key={n.id} className="flex cursor-pointer items-center gap-2 rounded-lg px-2 py-1.5 text-sm hover:bg-surface-hover">
                  <input
                    type="checkbox"
                    className="size-4 accent-[var(--accent)]"
                    checked={form.nodes.includes(n.id)}
                    onChange={(e) => setForm({ ...form, nodes: e.target.checked ? [...form.nodes, n.id] : form.nodes.filter((x) => x !== n.id) })}
                  />
                  <span className="min-w-0 flex-1 truncate">{n.name}</span>
                  <Badge>{n.protocol}</Badge>
                </label>
              ))}
            </div>
          </div>
        </div>
      </Dialog>
      {confirmNode}
    </div>
  )
}
