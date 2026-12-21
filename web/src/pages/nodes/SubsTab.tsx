import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, Pencil, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '../../shared/ui/badge'
import { Button } from '../../shared/ui/button'
import { Card } from '../../shared/ui/card'
import { useConfirm } from '../../shared/ui/confirm'
import { Dialog } from '../../shared/ui/dialog'
import { Input } from '../../shared/ui/input'
import { Field } from '../../shared/ui/label'
import { Switch } from '../../shared/ui/switch'
import { api, formatBytes, type SubItem } from '../../lib/api'
import { onError } from '../../lib/notify'
import { ScheduleCard } from '../../components/ScheduleCard'
import { useDirty } from '../../lib/useDirty'

type Form = { name: string; url: string; user_agent: string; exclude: string; via_proxy: boolean }
const emptyForm: Form = { name: '', url: '', user_agent: '', exclude: '', via_proxy: false }

type RefreshResp = {
  results: { name: string; error?: string; total?: number; added?: number; stale?: number; removed?: number; filtered?: number }[]
  reload_error?: string
  pending?: boolean
}

function Usage({ s }: { s: SubItem }) {
  const used = s.upload + s.download
  if (!s.total && !s.expire && !used) return null
  const pct = s.total ? Math.min(100, (used / s.total) * 100) : 0
  const exp = s.expire ? new Date(s.expire * 1000) : null
  const expired = exp && exp.getTime() < Date.now()
  return (
    <div className="mt-2 grid gap-1 text-xs text-muted">
      {s.total > 0 ? (
        <>
          <div className="h-1.5 overflow-hidden rounded-full bg-surface-2">
            <div className={pct > 90 ? 'h-full bg-danger' : 'h-full bg-accent'} style={{ width: `${pct}%` }} />
          </div>
          <span>
            已用 {formatBytes(used)} / {formatBytes(s.total)}
          </span>
        </>
      ) : (
        used > 0 && <span>已用 {formatBytes(used)}</span>
      )}
      {exp && <span className={expired ? 'text-danger' : ''}>{expired ? '已过期' : `到期 ${exp.toLocaleDateString()}`}</span>}
    </div>
  )
}

export function SubsTab() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const [dlg, setDlg] = useState<{ open: boolean; id?: string }>({ open: false })
  const [form, setForm] = useState<Form>(emptyForm)
  const dirty = useDirty(form, dlg.open)
  const subs = useQuery({ queryKey: ['subs'], queryFn: () => api<SubItem[]>('/api/subscriptions') })
  const refresh = () => {
    qc.invalidateQueries({ queryKey: ['subs'] })
    qc.invalidateQueries({ queryKey: ['nodes'] })
    qc.invalidateQueries({ queryKey: ['status'] })
    qc.invalidateQueries({ queryKey: ['groups'] })
  }
  const update = useMutation({
    mutationFn: (id?: string) => api<RefreshResp>(id ? `/api/subscriptions/${id}/refresh` : '/api/subscriptions/refresh', { method: 'POST' }),
    onSuccess: (r) => {
      for (const x of r.results) {
        if (x.error) toast.error(`${x.name}: ${x.error}`)
        else
          toast.success(
            `${x.name}: ${x.total} 个节点,新增 ${x.added}` +
              (x.removed ? `,移除 ${x.removed}` : '') +
              (x.stale ? `,${x.stale} 个失效但在使用中` : '') +
              (x.filtered ? `,过滤 ${x.filtered}` : ''),
          )
      }
      if (r.reload_error) toast.warning(`节点已更新,但应用失败: ${r.reload_error}`)
      else if (r.pending) toast.message('有未应用的更改,订阅节点将在点击顶部「应用」后生效')
    },
    onError,
    onSettled: refresh,
  })
  const save = useMutation({
    mutationFn: () => (dlg.id ? api(`/api/subscriptions/${dlg.id}`, { method: 'PUT', body: form }) : api('/api/subscriptions', { method: 'POST', body: form })),
    onSuccess: () => {
      toast.success(dlg.id ? '订阅已保存' : '订阅已添加,点「更新」拉取节点')
      setDlg({ open: false })
    },
    onError,
    onSettled: refresh,
  })
  const del = useMutation({
    mutationFn: (id: string) => api(`/api/subscriptions/${id}`, { method: 'DELETE' }),
    onError,
    onSettled: refresh,
  })
  const openEdit = (s?: SubItem) => {
    setForm(s ? { name: s.name, url: s.url, user_agent: s.user_agent, exclude: s.exclude, via_proxy: s.via_proxy } : emptyForm)
    setDlg({ open: true, id: s?.id })
  }

  return (
    <div className="grid gap-3">
      <ScheduleCard name="subs" hint="按计划更新全部订阅;没有未应用的更改时,更新后自动生效" />
      <div className="flex justify-end gap-2">
        <Button size="sm" loading={update.isPending && update.variables === undefined} disabled={!subs.data?.length} onClick={() => update.mutate(undefined)}>
          <RefreshCw className="size-4" /> 全部更新
        </Button>
        <Button size="sm" variant="primary" onClick={() => openEdit()}>
          <Plus className="size-4" /> 添加订阅
        </Button>
      </div>
      {(subs.data ?? []).length === 0 && <Card className="p-8 text-center text-sm text-muted">{subs.isLoading ? '加载中…' : '还没有订阅。'}</Card>}
      {(subs.data ?? []).map((s) => (
        <Card key={s.id} className="flex flex-wrap items-start gap-3 px-4 py-3">
          <div className="min-w-[13rem] flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="truncate font-medium">{s.name}</span>
              <Badge>{s.node_count} 节点</Badge>
              {s.via_proxy && <Badge tone="accent">经代理更新</Badge>}
              {s.exclude && <Badge>过滤: {s.exclude}</Badge>}
            </div>
            <div className="mt-0.5 text-xs text-muted">
              <span className="break-all">{s.url || s.host}</span> · {s.updated ? `更新于 ${new Date(s.updated).toLocaleString()}` : '尚未更新'}
            </div>
            <Usage s={s} />
            {s.last_error && <div className="mt-1 break-all text-xs text-danger">{s.last_error}</div>}
          </div>
          <div className="flex gap-1">
            <Button size="sm" loading={update.isPending && update.variables === s.id} onClick={() => update.mutate(s.id)}>
              <Download className="size-4" /> 更新
            </Button>
            <Button size="icon" variant="ghost" aria-label="编辑订阅" tooltip="编辑" onClick={() => openEdit(s)}>
              <Pencil className="size-4" />
            </Button>
            <Button
              size="icon"
              variant="ghost"
              aria-label="删除订阅"
              tooltip="删除订阅及其节点"
              onClick={async () => {
                if (await ask({ title: '删除订阅', body: `将同时删除「${s.name}」下的所有节点。`, danger: true, confirmLabel: '删除' })) del.mutate(s.id)
              }}
            >
              <Trash2 className="size-4" />
            </Button>
          </div>
        </Card>
      ))}
      <Dialog
        open={dlg.open}
        onOpenChange={(open) => setDlg((d) => ({ ...d, open }))}
        title={dlg.id ? '编辑订阅' : '添加订阅'}
        description="地址原样保存和显示,修改时可看到现有内容。"
        dirty={dirty}
        busy={save.isPending}
        footer={
          <Button variant="primary" loading={save.isPending} disabled={!dlg.id && !form.url.trim()} onClick={() => save.mutate()}>
            保存
          </Button>
        }
      >
        <div className="grid gap-4">
          <Field label="名称">
            <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="可留空,默认用域名" />
          </Field>
          <Field label="订阅地址" required={!dlg.id} hint={undefined}>
            <Input
              value={form.url}
              onChange={(e) => setForm({ ...form, url: e.target.value })}
              placeholder="https://example.com/sub?token=…"
              autoComplete="off"
            />
          </Field>
          <Field label="排除节点(正则)" hint="名称匹配的节点不导入,例如 过期|剩余|官网|到期">
            <Input value={form.exclude} onChange={(e) => setForm({ ...form, exclude: e.target.value })} />
          </Field>
          <Field label="User-Agent" hint="留空默认 v2rayN;部分机场按 UA 返回不同格式">
            <Input value={form.user_agent} onChange={(e) => setForm({ ...form, user_agent: e.target.value })} />
          </Field>
          <label className="flex items-center justify-between gap-3 rounded-xl border border-border px-3 py-2 text-sm">
            <span>
              经代理更新
              <span className="block text-xs text-muted">订阅地址被墙时使用(需透明代理已启用)</span>
            </span>
            <Switch checked={form.via_proxy} onCheckedChange={(v) => setForm({ ...form, via_proxy: v })} />
          </label>
        </div>
      </Dialog>
      {confirmNode}
    </div>
  )
}
