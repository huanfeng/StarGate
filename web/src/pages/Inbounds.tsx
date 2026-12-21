import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Copy, Pencil, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '../shared/ui/badge'
import { Button } from '../shared/ui/button'
import { Card } from '../shared/ui/card'
import { useConfirm } from '../shared/ui/confirm'
import { Dialog } from '../shared/ui/dialog'
import { Input } from '../shared/ui/input'
import { Field } from '../shared/ui/label'
import { Select } from '../shared/ui/select'
import { Switch } from '../shared/ui/switch'
import { TopBar } from '../shared/TopBar'
import { cn } from '../shared/lib/cn'
import { api, type GroupItem, type InboundItem, type MutateResp, type NodeItem, type StatusData } from '../lib/api'
import { notifySaved, onError } from '../lib/notify'
import { useDirty } from '../lib/useDirty'
import { ListenSelect } from '../components/ListenSelect'
import { RichSelect, type RichOption } from '../components/RichSelect'
import { useNodeLabel, useNodeRich } from '../lib/nodeLabel'

const PROTOS = [
  { value: 'mixed', label: 'SOCKS5 + HTTP', hint: '同一端口同时支持两种协议(推荐)' },
  { value: 'socks', label: 'SOCKS5', hint: '支持 UDP' },
  { value: 'http', label: 'HTTP', hint: '仅 TCP,浏览器/系统代理常用' },
]
const protoLabel = (p: string) => PROTOS.find((x) => x.value === p)?.label ?? p

const empty: InboundItem = { name: '', enabled: true, protocol: 'mixed', listen: '127.0.0.1', listens: ['127.0.0.1'], port: 7890, target: '', split: true }

/** 出口选项:跟随分流 / 当前全局出口 / 直连 / 节点组 / 节点 */
function useTargets() {
  const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<NodeItem[]>('/api/nodes') })
  const groups = useQuery({ queryKey: ['groups'], queryFn: () => api<GroupItem[]>('/api/groups') })
  const nl = useNodeLabel()
  const rich = useNodeRich()
  const options: RichOption[] = [
    { value: 'rules', label: '跟随分流规则', text: '跟随分流规则', hint: '与透明代理相同:按代理模式和规则分流' },
    { value: 'proxy', label: '当前全局出口', text: '当前全局出口', hint: '全部走当前选择的节点/节点组' },
    { value: 'direct', label: '直连', text: '直连' },
    ...(groups.data ?? []).map((g) => ({
      value: `group:${g.id}`,
      label: (
        <span className="inline-flex items-center gap-1.5">
          <Badge tone="accent">节点组</Badge>
          {g.name}
        </span>
      ),
      text: `[节点组] ${g.name}`,
    })),
    ...(nodes.data ?? []).filter((n) => !n.stale).map((n) => ({ value: `node:${n.id}`, label: rich(n, true), text: nl(n) })),
  ]
  const label = (t?: string) => options.find((o) => o.value === (t || 'rules'))?.text ?? t ?? ''
  return { options, label }
}

function proxyURL(x: InboundItem) {
  const first = (x.listens ?? [x.listen])[0] ?? x.listen
  const host = first === '0.0.0.0' || first === '::' ? window.location.hostname : first
  const auth = x.user ? `${encodeURIComponent(x.user)}:${encodeURIComponent(x.pass ?? '')}@` : ''
  const scheme = x.protocol === 'http' ? 'http' : 'socks5'
  return `${scheme}://${auth}${host}:${x.port}`
}

export default function Inbounds() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const q = useQuery({ queryKey: ['inbounds'], queryFn: () => api<InboundItem[]>('/api/inbounds') })
  const { options, label } = useTargets()
  const [dlg, setDlg] = useState<{ open: boolean; index?: number }>({ open: false })
  const [form, setForm] = useState<InboundItem>(empty)
  const dirty = useDirty(form, dlg.open)
  const list = q.data ?? []
  const status = useQuery({ queryKey: ['status'], queryFn: () => api<StatusData>('/api/status') })
  const client = status.data?.run_mode === 'client'
  const sysIn = status.data?.sys_proxy_inbound
  const sysMode = status.data?.system_proxy_mode
  const put = useMutation({
    mutationFn: (next: InboundItem[]) => api<MutateResp>('/api/inbounds', { method: 'PUT', body: next }),
    onSuccess: (r) => {
      notifySaved(r, '代理入站已保存')
      setDlg({ open: false })
    },
    onError,
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['inbounds'] })
      qc.invalidateQueries({ queryKey: ['status'] })
    },
  })
  const open = (index?: number) => {
    const used = new Set(list.map((x) => x.port))
    let port = 7890
    while (used.has(port)) port++
    setForm(index === undefined ? { ...empty, port } : { ...list[index] })
    setDlg({ open: true, index })
  }
  const submit = () => {
    const next = [...list]
    const target = form.target === 'rules' ? '' : form.target
    const item = { ...form, target, split: !!target && target !== 'direct' && !!form.split }
    if (dlg.index === undefined) next.push(item)
    else next[dlg.index] = item
    put.mutate(next)
  }
  const copy = async (x: InboundItem) => {
    try {
      await navigator.clipboard.writeText(proxyURL(x))
      toast.success('代理地址已复制')
    } catch {
      toast.message(proxyURL(x))
    }
  }
  const set = (p: Partial<InboundItem>) => setForm({ ...form, ...p })

  return (
    <div className="mx-auto grid w-full max-w-4xl gap-4 p-4 md:p-6">
      <TopBar
        title="代理入站"
        desc="在本机开放 SOCKS5 / HTTP 代理端口,供不改网关的设备或应用使用。每个端口可以单独指定出口,例如一个端口固定走日本节点、另一个固定直连。"
      />
      <div className="flex justify-end">
        <Button size="sm" variant="primary" onClick={() => open()}>
          <Plus className="size-4" /> 添加入站
        </Button>
      </div>
      {client && (
        <Card className="px-4 py-3 text-sm text-muted">
          {sysIn ? (
            <>
              客户端模式下,<b className="text-text">系统代理</b>
              {sysMode === 'set' ? '会' : '(当前为「' + (sysMode === 'clear' ? '清除' : '不改变') + '」,不会)'}指向第一个启用的「SOCKS5 +
              HTTP」或「HTTP」入站,即 「{sysIn.name}」{sysIn.addr},并按它的出口设置转发。至少要保留一个这样的入站,不能全部删除或停用。
            </>
          ) : (
            <span className="text-warning">没有可用于系统代理的入站(需要启用的「SOCKS5 + HTTP」或「HTTP」入站)。</span>
          )}
        </Card>
      )}
      {list.length === 0 && (
        <Card className="p-8 text-center text-sm text-muted">{q.isLoading ? '加载中…' : '还没有代理入站。点击「添加入站」开放一个 SOCKS5/HTTP 端口。'}</Card>
      )}
      <div className="grid gap-2">
        {list.map((x, i) => (
          <Card key={x.id ?? i} className={cn('flex flex-wrap items-center gap-3 px-4 py-3', !x.enabled && 'opacity-60')}>
            <div className="min-w-[13rem] flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{x.name}</span>
                <Badge>{protoLabel(x.protocol)}</Badge>
                {client && sysIn && x.enabled && sysIn.id === x.id && <Badge tone="accent">系统代理使用</Badge>}
                {x.user ? <Badge tone="success">需认证</Badge> : <Badge tone="warning">无认证</Badge>}
              </div>
              <div className="mt-0.5 flex flex-wrap gap-x-3 text-xs text-muted">
                <span className="tabular-nums">
                  {(x.listens ?? [x.listen]).join(', ')}:{x.port}
                </span>
                <span>
                  出口:{label(x.target)}
                  {x.split && x.target && x.target !== 'direct' ? '(应用分流)' : ''}
                </span>
              </div>
            </div>
            <div className="flex items-center gap-1">
              <Switch
                checked={x.enabled}
                disabled={client && sysIn?.id === x.id}
                aria-label={`启用 ${x.name}`}
                onCheckedChange={(on) => put.mutate(list.map((y, j) => (j === i ? { ...y, enabled: on } : y)))}
              />
              <Button size="icon" variant="ghost" aria-label="复制代理地址" tooltip="复制代理地址" onClick={() => copy(x)}>
                <Copy className="size-4" />
              </Button>
              <Button size="icon" variant="ghost" aria-label="编辑入站" tooltip="编辑" onClick={() => open(i)}>
                <Pencil className="size-4" />
              </Button>
              <Button
                size="icon"
                variant="ghost"
                aria-label="删除入站"
                tooltip={client && sysIn?.id === x.id ? '系统代理的入口,不能删除' : '删除'}
                disabled={client && sysIn?.id === x.id}
                onClick={async () => {
                  if (await ask({ title: '删除代理入站', body: `确定删除「${x.name}」(端口 ${x.port})?`, danger: true, confirmLabel: '删除' }))
                    put.mutate(list.filter((_, j) => j !== i))
                }}
              >
                <Trash2 className="size-4" />
              </Button>
            </div>
          </Card>
        ))}
      </div>
      <Dialog
        open={dlg.open}
        onOpenChange={(o) => setDlg((d) => ({ ...d, open: o }))}
        title={dlg.index === undefined ? '添加代理入站' : '编辑代理入站'}
        dirty={dirty}
        busy={put.isPending}
        footer={
          <Button variant="primary" loading={put.isPending} disabled={!form.port} onClick={submit}>
            保存
          </Button>
        }
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="名称">
            <Input value={form.name} onChange={(e) => set({ name: e.target.value })} placeholder="如:日本出口" />
          </Field>
          <Field label="协议">
            <Select value={form.protocol} onValueChange={(v) => set({ protocol: v as InboundItem['protocol'] })} options={PROTOS} />
          </Field>
          <Field
            label="监听地址"
            hint={
              (form.listens ?? [form.listen]).some((a) => a !== '127.0.0.1') && !form.user
                ? '⚠ 监听了非本机地址且没有设置认证:该网络里的任何设备都能使用这个代理'
                : '可多选;默认仅本机(127.0.0.1)'
            }
          >
            <ListenSelect value={form.listens ?? [form.listen]} onChange={(v) => set({ listens: v, listen: v[0] })} />
          </Field>
          <Field label="端口">
            <Input type="number" min={1} max={65535} value={form.port} onChange={(e) => set({ port: Number(e.target.value) })} />
          </Field>
          <Field label="用户名" hint="留空则不需要认证(仅建议在可信局域网)">
            <Input value={form.user ?? ''} onChange={(e) => set({ user: e.target.value })} autoComplete="off" />
          </Field>
          <Field label="密码">
            <Input value={form.pass ?? ''} onChange={(e) => set({ pass: e.target.value })} autoComplete="off" spellCheck={false} />
          </Field>
          <Field label="出口" className="sm:col-span-2">
            <RichSelect value={form.target || 'rules'} onValueChange={(v) => set({ target: v })} options={options} />
          </Field>
          {form.target && form.target !== 'rules' && form.target !== 'direct' && (
            <Field label="应用分流规则" className="sm:col-span-2">
              <div className="flex items-start gap-3">
                <Switch checked={!!form.split} onCheckedChange={(on) => set({ split: on })} aria-label="应用分流规则" />
                <p className="text-xs text-muted">
                  开:局域网/国内直连、广告屏蔽、自定义规则照常生效,只有需要代理的流量走所选出口;关:该入站的全部流量都走所选出口。
                </p>
              </div>
            </Field>
          )}
        </div>
      </Dialog>
      {confirmNode}
    </div>
  )
}
