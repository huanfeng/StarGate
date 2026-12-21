import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, Pencil, Plus, Sparkles, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { Badge } from '../shared/ui/badge'
import { Button } from '../shared/ui/button'
import { Card } from '../shared/ui/card'
import { useConfirm } from '../shared/ui/confirm'
import { Dialog } from '../shared/ui/dialog'
import { Input, Textarea } from '../shared/ui/input'
import { Field } from '../shared/ui/label'
import { Popover, PopoverClose } from '../shared/ui/popover'
import { Select } from '../shared/ui/select'
import { Switch } from '../shared/ui/switch'
import { TopBar } from '../shared/TopBar'
import { cn } from '../shared/lib/cn'
import { Segmented } from '../components/Segmented'
import { api, MODE_HINT, MODE_LABEL, type GroupItem, type MutateResp, type NodeItem, type ProxyMode, type RuleItem, type StatusData } from '../lib/api'
import { notifySaved, onError } from '../lib/notify'
import { useDirty } from '../lib/useDirty'
import { RichSelect, type RichOption } from '../components/RichSelect'
import { useNodeLabel, useNodeRich } from '../lib/nodeLabel'

/** 常用规则预设 */
const PRESETS: { label: string; rule: Omit<RuleItem, 'enabled'> }[] = [
  { label: 'BT 下载直连', rule: { name: 'BT 下载直连', protocol: ['bittorrent'], target: 'direct' } },
  { label: 'ChatGPT / OpenAI 走代理', rule: { name: 'OpenAI', domains: ['geosite:openai'], target: 'proxy' } },
  { label: 'Telegram 走代理', rule: { name: 'Telegram', domains: ['geosite:telegram'], ips: ['geoip:telegram'], target: 'proxy' } },
  { label: 'Netflix 走代理', rule: { name: 'Netflix', domains: ['geosite:netflix'], target: 'proxy' } },
  { label: 'YouTube / Google 走代理', rule: { name: 'Google', domains: ['geosite:google', 'geosite:youtube'], target: 'proxy' } },
  { label: '内网域名直连(把域名改成你自己的)', rule: { name: '内网域名直连', domains: ['domain:example.lan'], target: 'direct' } },
  { label: 'Apple 国内服务直连', rule: { name: 'Apple 直连', domains: ['geosite:apple-cn'], target: 'direct' } },
  { label: '微软国内服务直连', rule: { name: '微软直连', domains: ['geosite:microsoft@cn'], target: 'direct' } },
  { label: '游戏平台下载直连', rule: { name: '游戏下载直连', domains: ['geosite:category-games@cn'], target: 'direct' } },
]

type Form = { name: string; target: string; domains: string; ips: string; ports: string; network: string; protocol: string[]; sources: string; process: string }
const toForm = (r?: RuleItem): Form => ({
  name: r?.name ?? '',
  target: r?.target ?? 'proxy',
  domains: (r?.domains ?? []).join('\n'),
  ips: (r?.ips ?? []).join('\n'),
  ports: r?.ports ?? '',
  network: r?.network || 'any',
  protocol: r?.protocol ?? [],
  sources: (r?.sources ?? []).join('\n'),
  process: (r?.process ?? []).join('\n'),
})
const lines = (s: string) =>
  s
    .split(/[\n,]/)
    .map((x) => x.trim())
    .filter(Boolean)

function useTargets() {
  const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<NodeItem[]>('/api/nodes') })
  const groups = useQuery({ queryKey: ['groups'], queryFn: () => api<GroupItem[]>('/api/groups') })
  const nl = useNodeLabel()
  const rich = useNodeRich()
  return useMemo(() => {
    const opts: RichOption[] = [
      { value: 'proxy', label: '代理(全局出口)', text: '代理(全局出口)' },
      { value: 'direct', label: '直连', text: '直连' },
      { value: 'block', label: '阻断', text: '阻断' },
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
      ...(nodes.data ?? []).map((n) => ({
        value: `node:${n.id}`,
        label: (
          <span className="inline-flex flex-wrap items-center gap-1.5">
            <Badge>节点</Badge>
            {rich(n, true)}
          </span>
        ),
        text: `[节点] ${nl(n)}`,
      })),
    ]
    const label = (t: string) => opts.find((o) => o.value === t)?.text ?? t
    return { opts, label }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nodes.data, groups.data, nl, rich])
}

function targetTone(t: string): 'success' | 'danger' | 'accent' | 'neutral' {
  if (t === 'direct') return 'success'
  if (t === 'block') return 'danger'
  return 'accent'
}

function summary(r: RuleItem): string {
  const parts: string[] = []
  if (r.domains?.length) parts.push(r.domains.slice(0, 3).join(', ') + (r.domains.length > 3 ? ` 等 ${r.domains.length} 项` : ''))
  if (r.ips?.length) parts.push(r.ips.slice(0, 3).join(', ') + (r.ips.length > 3 ? ` 等 ${r.ips.length} 项` : ''))
  if (r.ports) parts.push(`端口 ${r.ports}`)
  if (r.network) parts.push(r.network.toUpperCase())
  if (r.protocol?.length) parts.push(`协议 ${r.protocol.join('/')}`)
  if (r.sources?.length) parts.push(`来源 ${r.sources.join(', ')}`)
  if (r.process?.length) parts.push(`应用 ${r.process.join(', ')}`)
  return parts.join(' · ')
}

function ModeCard() {
  const qc = useQueryClient()
  const status = useQuery({ queryKey: ['status'], queryFn: () => api<StatusData>('/api/status') })
  const setMode = useMutation({
    mutationFn: (mode: ProxyMode) => api<MutateResp>('/api/mode', { method: 'PUT', body: { mode } }),
    onSuccess: (r, m) => notifySaved(r, `代理模式已改为「${MODE_LABEL[m]}」`),
    onError,
    onSettled: () => qc.invalidateQueries({ queryKey: ['status'] }),
  })
  const mode = status.data?.proxy_mode ?? 'rule'
  return (
    <Card className="grid gap-3 p-5">
      <div>
        <h2 className="font-semibold">代理模式</h2>
        <p className="mt-1 text-sm text-muted">{MODE_HINT[mode]}</p>
      </div>
      <Segmented
        value={mode}
        disabled={setMode.isPending}
        onChange={(m) => setMode.mutate(m)}
        options={(Object.keys(MODE_LABEL) as ProxyMode[]).map((k) => [k, MODE_LABEL[k]] as const)}
      />
      <p className="text-xs text-muted">
        判定顺序:设备访问控制 → 屏蔽 QUIC/广告 → 下方自定义规则(自上而下,命中即止)→ 局域网直连 → 代理模式。DNS 防污染等选项在
        <Link to="/settings" className="mx-1 text-accent">
          设置
        </Link>
        中。
      </p>
    </Card>
  )
}

export default function Rules() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const rules = useQuery({ queryKey: ['rules'], queryFn: () => api<RuleItem[]>('/api/rules') })
  const { opts, label } = useTargets()
  const st = useQuery({ queryKey: ['status'], queryFn: () => api<StatusData>('/api/status') })
  const client = st.data?.run_mode === 'client'
  const [dlg, setDlg] = useState<{ open: boolean; index?: number }>({ open: false })
  const [form, setForm] = useState<Form>(toForm())
  const dirty = useDirty(form, dlg.open)
  const list = rules.data ?? []

  const put = useMutation({
    mutationFn: (next: RuleItem[]) => api<MutateResp>('/api/rules', { method: 'PUT', body: next }),
    onSuccess: (r) => {
      notifySaved(r, '规则已保存')
      setDlg({ open: false })
    },
    onError,
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['rules'] })
      qc.invalidateQueries({ queryKey: ['status'] })
    },
  })
  const commit = (next: RuleItem[]) => put.mutate(next)
  const move = (i: number, d: -1 | 1) => {
    const next = [...list]
    ;[next[i], next[i + d]] = [next[i + d], next[i]]
    commit(next)
  }
  const saveForm = () => {
    const r: RuleItem = {
      ...(dlg.index !== undefined ? list[dlg.index] : { enabled: true }),
      name: form.name.trim(),
      target: form.target,
      domains: lines(form.domains),
      ips: lines(form.ips),
      ports: form.ports.trim(),
      network: form.network === 'any' ? '' : (form.network as 'tcp' | 'udp'),
      protocol: form.protocol,
      sources: lines(form.sources),
      process: lines(form.process),
    }
    const next = [...list]
    if (dlg.index !== undefined) next[dlg.index] = r
    else next.push(r)
    commit(next)
  }

  return (
    <div className="mx-auto grid w-full max-w-5xl gap-4 p-4 md:p-6">
      <TopBar title="分流规则" />
      <ModeCard />
      <Card className="grid gap-3 p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="font-semibold">自定义规则</h2>
            <p className="mt-1 text-sm text-muted">优先于代理模式。可指定域名、IP、端口、协议,出口可以是代理、直连、阻断或某个节点/节点组。</p>
          </div>
          <div className="flex gap-2">
            <Popover
              side="bottom"
              align="end"
              className="w-64 p-1"
              trigger={
                <Button size="sm">
                  <Sparkles className="size-4" /> 常用预设
                </Button>
              }
            >
              <div className="grid gap-0.5">
                {PRESETS.map((p) => (
                  <PopoverClose asChild key={p.label}>
                    <button
                      type="button"
                      className="rounded-lg px-3 py-2 text-left text-sm hover:bg-surface-hover"
                      onClick={() => commit([...list, { ...p.rule, enabled: true }])}
                    >
                      {p.label}
                    </button>
                  </PopoverClose>
                ))}
              </div>
            </Popover>
            <Button
              size="sm"
              variant="primary"
              onClick={() => {
                setForm(toForm())
                setDlg({ open: true })
              }}
            >
              <Plus className="size-4" /> 添加规则
            </Button>
          </div>
        </div>
        {list.length === 0 && <p className="py-6 text-center text-sm text-muted">{rules.isLoading ? '加载中…' : '暂无自定义规则,完全按代理模式分流。'}</p>}
        <div className="grid gap-2">
          {list.map((r, i) => (
            <div key={r.id ?? i} className={cn('flex flex-wrap items-center gap-3 rounded-xl border border-border px-3 py-2.5', !r.enabled && 'opacity-60')}>
              <span className="w-6 text-center text-xs text-muted">{i + 1}</span>
              <div className="min-w-[13rem] flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{r.name}</span>
                  <Badge tone={targetTone(r.target)}>→ {label(r.target)}</Badge>
                </div>
                <div className="mt-0.5 truncate text-xs text-muted">{summary(r)}</div>
              </div>
              <div className="flex items-center gap-1">
                <Switch
                  checked={r.enabled}
                  aria-label="启用规则"
                  disabled={put.isPending}
                  onCheckedChange={(v) => commit(list.map((x, j) => (j === i ? { ...x, enabled: v } : x)))}
                />
                <Button size="icon" variant="ghost" aria-label="上移" tooltip="上移" disabled={i === 0 || put.isPending} onClick={() => move(i, -1)}>
                  <ArrowUp className="size-4" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label="下移"
                  tooltip="下移"
                  disabled={i === list.length - 1 || put.isPending}
                  onClick={() => move(i, 1)}
                >
                  <ArrowDown className="size-4" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label="编辑规则"
                  tooltip="编辑"
                  onClick={() => {
                    setForm(toForm(r))
                    setDlg({ open: true, index: i })
                  }}
                >
                  <Pencil className="size-4" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label="删除规则"
                  tooltip="删除"
                  onClick={async () => {
                    if (await ask({ title: '删除规则', body: `确定删除「${r.name}」?`, danger: true, confirmLabel: '删除' }))
                      commit(list.filter((_, j) => j !== i))
                  }}
                >
                  <Trash2 className="size-4" />
                </Button>
              </div>
            </div>
          ))}
        </div>
      </Card>
      <Dialog
        open={dlg.open}
        onOpenChange={(open) => setDlg((d) => ({ ...d, open }))}
        title={dlg.index !== undefined ? '编辑规则' : '添加规则'}
        description="各条件之间是「并且」关系;同一条件内的多项是「或」关系。"
        dirty={dirty}
        busy={put.isPending}
        className="max-w-2xl"
        footer={
          <Button variant="primary" loading={put.isPending} disabled={!form.name.trim()} onClick={saveForm}>
            保存
          </Button>
        }
      >
        <div className="grid gap-4 md:grid-cols-2">
          <Field label="名称" required>
            <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
          </Field>
          <Field label="出口">
            <RichSelect value={form.target} onValueChange={(v) => setForm({ ...form, target: v })} options={opts} />
          </Field>
          <Field
            label="域名"
            className="md:col-span-2"
            hint="每行一个:geosite:netflix、domain:example.com(含子域名)、full:a.example.com、keyword:google、regexp:正则,或直接写域名。出口为「直连」的规则,这些域名也会用「国内 DNS」解析(内网域名请把国内 DNS 设为能解析它们的路由器/内网 DNS)"
          >
            <Textarea rows={4} value={form.domains} onChange={(e) => setForm({ ...form, domains: e.target.value })} spellCheck={false} />
          </Field>
          <Field label="IP" hint="每行一个:IP、CIDR 或 geoip:telegram">
            <Textarea rows={3} value={form.ips} onChange={(e) => setForm({ ...form, ips: e.target.value })} spellCheck={false} />
          </Field>
          {(client || form.process.trim() !== '') && (
            <Field label="应用(进程名)" hint="仅客户端模式:每行一个进程名,如 chrome.exe、curl(也可写完整路径);只匹配本机发起、经 PGM 的连接">
              <Textarea rows={3} value={form.process} onChange={(e) => setForm({ ...form, process: e.target.value })} spellCheck={false} />
            </Field>
          )}
          <Field label="来源设备" hint="每行一个客户端 IP 或网段">
            <Textarea rows={3} value={form.sources} onChange={(e) => setForm({ ...form, sources: e.target.value })} spellCheck={false} />
          </Field>
          <Field label="目标端口" hint="如 443 或 1000-2000,8080">
            <Input value={form.ports} onChange={(e) => setForm({ ...form, ports: e.target.value })} />
          </Field>
          <Field label="网络">
            <Select
              value={form.network}
              onValueChange={(v) => setForm({ ...form, network: v })}
              options={[
                { value: 'any', label: '不限' },
                { value: 'tcp', label: 'TCP' },
                { value: 'udp', label: 'UDP' },
              ]}
            />
          </Field>
          <div className="grid gap-1.5 md:col-span-2">
            <span className="text-[13px] font-medium">协议(流量嗅探)</span>
            <div className="flex flex-wrap gap-3 text-sm">
              {['http', 'tls', 'quic', 'bittorrent'].map((p) => (
                <label key={p} className="flex items-center gap-1.5">
                  <input
                    type="checkbox"
                    className="size-4 accent-[var(--accent)]"
                    checked={form.protocol.includes(p)}
                    onChange={(e) => setForm({ ...form, protocol: e.target.checked ? [...form.protocol, p] : form.protocol.filter((x) => x !== p) })}
                  />
                  {p}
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
