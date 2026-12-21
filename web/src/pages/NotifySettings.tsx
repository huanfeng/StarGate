import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Send, SlidersHorizontal, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { Badge } from '../shared/ui/badge'
import { Button } from '../shared/ui/button'
import { useConfirm } from '../shared/ui/confirm'
import { Dialog } from '../shared/ui/dialog'
import { Input } from '../shared/ui/input'
import { Field } from '../shared/ui/label'
import { Select } from '../shared/ui/select'
import { Switch } from '../shared/ui/switch'
import { Tooltip } from '../shared/ui/tooltip'
import { api, type NotifyChannel, type NotifyConfig, type NotifyData, type NotifyLevel } from '../lib/api'
import { onError } from '../lib/notify'
import { useDirty } from '../lib/useDirty'

const LEVELS: { value: NotifyLevel; label: string }[] = [
  { value: 'info', label: '信息' },
  { value: 'warn', label: '警告' },
  { value: 'error', label: '错误' },
]
const levelTone = { info: 'neutral', warn: 'warning', error: 'danger' } as const
const levelName = { info: '信息', warn: '警告', error: '错误' } as const
const resultTone = { sent: 'success', failed: 'danger', dropped: 'warning' } as const
const resultName = { sent: '已送达', failed: '失败', dropped: '丢弃' } as const

const emptyCh: NotifyChannel = { id: '', name: '', type: 'feishu', url: '', secret: '', enabled: true, min_level: 'info', via_proxy: false }

const hhmm = (s: string) => new Date(s).toLocaleString('zh-CN', { hour12: false })

/** 设置页「通知」卡片的内容:所有修改立即保存并生效,不需要「应用」。 */
export default function NotifySettings() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const q = useQuery({ queryKey: ['notify'], queryFn: () => api<NotifyData>('/api/notify'), refetchInterval: 10000 })
  const [evDlg, setEvDlg] = useState(false)
  const [dlg, setDlg] = useState<{ open: boolean; index?: number }>({ open: false })
  const [form, setForm] = useState<NotifyChannel>(emptyCh)
  const dirty = useDirty(form, dlg.open)
  const save = useMutation({
    mutationFn: (c: NotifyConfig) => api<NotifyData>('/api/notify', { method: 'PUT', body: c }),
    onSuccess: (d) => {
      qc.setQueryData(['notify'], d)
      setDlg({ open: false })
    },
    onError,
  })
  const test = useMutation({
    mutationFn: (body: { id?: string; channel?: NotifyChannel }) => api<{ ok: boolean; error?: string }>('/api/notify/test', { method: 'POST', body }),
    onSuccess: (r) => (r.ok ? toast.success('测试消息已发送') : toast.error('发送失败: ' + r.error)),
    onError,
  })
  const clear = useMutation({
    mutationFn: () => api('/api/notify/clear', { method: 'POST' }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['notify'] }),
    onError,
  })
  if (!q.data) return null
  const { config: cfg, catalog, status } = q.data
  const ev = (t: string) => {
    const d = catalog.find((x) => x.type === t)!
    const o = cfg.events?.[t]
    return { enabled: o ? o.enabled : d.default, level: (o?.level || d.level) as NotifyLevel }
  }
  const setEv = (t: string, patch: Partial<{ enabled: boolean; level: NotifyLevel }>) =>
    save.mutate({ ...cfg, events: { ...cfg.events, [t]: { ...ev(t), ...patch } } })
  const groups = [...new Set(catalog.map((d) => d.group))]
  const channels = cfg.channels ?? []

  const submit = () => {
    const next = [...channels]
    if (dlg.index === undefined) next.push(form)
    else next[dlg.index] = form
    save.mutate({ ...cfg, channels: next })
  }

  return (
    <div className="grid gap-5 md:col-span-2">
      <label className="flex items-center justify-between gap-3 rounded-xl border border-border px-3 py-2 text-sm">
        <span>
          启用通知
          <span className="block text-xs text-muted">总开关;关闭后所有通道都不再发送(队列中未发送的也会被丢弃)</span>
        </span>
        <Switch checked={cfg.enabled} onCheckedChange={(v) => save.mutate({ ...cfg, enabled: v })} />
      </label>

      <div className="grid gap-2">
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-medium">通知通道</h3>
          <Button
            size="sm"
            onClick={() => {
              setForm({ ...emptyCh })
              setDlg({ open: true })
            }}
          >
            <Plus className="size-4" />
            添加通道
          </Button>
        </div>
        {channels.length === 0 && (
          <p className="rounded-xl border border-dashed border-border px-3 py-4 text-center text-xs text-muted">
            还没有通道。添加飞书机器人或通用 Webhook 后才会发送。
          </p>
        )}
        {channels.map((c, i) => (
          <div key={c.id} className="flex min-w-0 items-center gap-3 rounded-xl border border-border px-3 py-2">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <span className="font-medium">{c.name}</span>
                <Badge>{c.type === 'feishu' ? '飞书' : 'Webhook'}</Badge>
                <Badge tone={levelTone[c.min_level ?? 'info']}>≥ {levelName[c.min_level ?? 'info']}</Badge>
                {c.via_proxy && <Badge>经代理</Badge>}
              </div>
              <div className="truncate text-xs text-muted">{c.url}</div>
            </div>
            <Tooltip content="发送一条测试消息">
              <Button
                size="icon"
                variant="ghost"
                loading={test.isPending && test.variables?.id === c.id}
                onClick={() => test.mutate({ id: c.id })}
                aria-label="测试"
              >
                <Send className="size-4" />
              </Button>
            </Tooltip>
            <Button
              size="icon"
              variant="ghost"
              aria-label="编辑"
              onClick={() => {
                setForm({ ...c })
                setDlg({ open: true, index: i })
              }}
            >
              <Pencil className="size-4" />
            </Button>
            <Button
              size="icon"
              variant="ghost"
              aria-label="删除"
              onClick={async () => {
                if (await ask({ title: '删除通知通道', body: `确定删除「${c.name}」?`, danger: true, confirmLabel: '删除' }))
                  save.mutate({ ...cfg, channels: channels.filter((_, j) => j !== i) })
              }}
            >
              <Trash2 className="size-4" />
            </Button>
            <Switch
              checked={c.enabled}
              onCheckedChange={(v) => save.mutate({ ...cfg, channels: channels.map((x, j) => (j === i ? { ...x, enabled: v } : x)) })}
              aria-label="启用"
            />
          </div>
        ))}
      </div>

      <div className="flex min-w-0 items-center gap-3 rounded-xl border border-border px-3 py-2">
        <div className="min-w-0 flex-1 text-sm">
          事件与级别
          <span className="block text-xs text-muted">
            已启用 {catalog.filter((d) => ev(d.type).enabled).length} / {catalog.length} 项 · 节流 {cfg.throttle ?? 300} 秒 · 补发保留 {cfg.max_age ?? 24} 小时
          </span>
        </div>
        <Button size="sm" onClick={() => setEvDlg(true)}>
          <SlidersHorizontal className="size-4" />
          配置事件
        </Button>
      </div>

      <Dialog
        open={evDlg}
        onOpenChange={setEvDlg}
        title="通知事件"
        description="选择哪些事件要通知、各自的级别;修改立即保存。"
        className="max-w-3xl"
        footer={
          <Button variant="primary" onClick={() => setEvDlg(false)}>
            完成
          </Button>
        }
      >
        <div className="grid gap-4">
          <div className="grid gap-3 md:grid-cols-2">
            {groups.map((g) => (
              <div key={g} className="grid content-start gap-1 rounded-xl border border-border p-2">
                <div className="px-1 text-xs font-medium text-muted">{g}</div>
                {catalog
                  .filter((d) => d.group === g)
                  .map((d) => {
                    const e = ev(d.type)
                    return (
                      <div key={d.type} className="flex min-w-0 items-center gap-2 rounded-lg px-1 py-1 hover:bg-surface-hover">
                        <Switch checked={e.enabled} onCheckedChange={(v) => setEv(d.type, { enabled: v })} aria-label={d.name} />
                        <Tooltip content={d.desc}>
                          <span className="min-w-0 flex-1 truncate text-sm">{d.name}</span>
                        </Tooltip>
                        <div className="w-24 shrink-0">
                          <Select value={e.level} onValueChange={(v) => setEv(d.type, { level: v as NotifyLevel })} options={LEVELS} disabled={!e.enabled} />
                        </div>
                      </div>
                    )
                  })}
              </div>
            ))}
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="节流窗口(秒)" hint="同一事件、同一对象在窗口内只发一条,期间的次数合并进下一条。默认 300">
              <Input
                type="number"
                min={0}
                key={cfg.throttle}
                defaultValue={cfg.throttle}
                onBlur={(e) => Number(e.target.value) !== cfg.throttle && save.mutate({ ...cfg, throttle: Number(e.target.value) })}
              />
            </Field>
            <Field label="补发保留(小时)" hint="网络不通时留在队列里重试(30 秒起指数退避,最长 10 分钟一次),超时放弃。默认 24">
              <Input
                type="number"
                min={1}
                key={cfg.max_age}
                defaultValue={cfg.max_age}
                onBlur={(e) => Number(e.target.value) !== cfg.max_age && save.mutate({ ...cfg, max_age: Number(e.target.value) })}
              />
            </Field>
          </div>
        </div>
      </Dialog>

      <div className="grid gap-2">
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-medium">
            发送状态
            {status.queue.length > 0 && (
              <Badge tone="warning" className="ml-2">
                {status.queue.length} 条待发送
              </Badge>
            )}
          </h3>
          {status.queue.length > 0 && (
            <Button size="sm" variant="ghost" loading={clear.isPending} onClick={() => clear.mutate()}>
              清空队列
            </Button>
          )}
        </div>
        {status.queue.map((it) => (
          <div key={it.id} className="flex min-w-0 items-center gap-2 rounded-xl border border-border px-3 py-1.5 text-xs">
            <Badge tone={levelTone[it.level]}>{levelName[it.level]}</Badge>
            <span className="min-w-0 flex-1 truncate">
              {it.event.title ?? it.event.type} → {it.channel_name}
            </span>
            <Tooltip content={it.last_error || '等待发送'}>
              <span className="shrink-0 text-muted">
                第 {it.tries + 1} 次尝试 · {hhmm(it.next)}
              </span>
            </Tooltip>
          </div>
        ))}
        {status.history.slice(0, 10).map((r, i) => (
          <div key={i} className="flex min-w-0 items-center gap-2 rounded-xl border border-border px-3 py-1.5 text-xs">
            <Badge tone={resultTone[r.result]}>{resultName[r.result]}</Badge>
            <Badge tone={levelTone[r.level]}>{levelName[r.level]}</Badge>
            <span className="min-w-0 flex-1 truncate">
              {r.title} → {r.channel}
              {r.delayed && <span className="text-muted"> (补发)</span>}
            </span>
            {r.error ? (
              <Tooltip content={r.error}>
                <span className="max-w-[40%] shrink-0 truncate text-danger">{r.error}</span>
              </Tooltip>
            ) : (
              <span className="shrink-0 text-muted">{hhmm(r.time)}</span>
            )}
          </div>
        ))}
        {status.queue.length === 0 && status.history.length === 0 && <p className="text-xs text-muted">还没有发送记录。</p>}
      </div>

      <Dialog
        open={dlg.open}
        onOpenChange={(o) => setDlg((d) => ({ ...d, open: o }))}
        title={dlg.index === undefined ? '添加通知通道' : '编辑通知通道'}
        dirty={dirty}
        busy={save.isPending}
        footer={
          <div className="flex gap-2">
            <Button loading={test.isPending && !!test.variables?.channel} disabled={!form.url} onClick={() => test.mutate({ channel: form })}>
              发送测试
            </Button>
            <Button variant="primary" loading={save.isPending} disabled={!form.url} onClick={submit}>
              保存
            </Button>
          </div>
        }
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="名称">
            <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="如:运维群" />
          </Field>
          <Field label="类型">
            <Select
              value={form.type}
              onValueChange={(v) => setForm({ ...form, type: v as NotifyChannel['type'] })}
              options={[
                { value: 'feishu', label: '飞书自定义机器人' },
                { value: 'webhook', label: '通用 Webhook(JSON POST)' },
              ]}
            />
          </Field>
          <Field
            label={form.type === 'feishu' ? 'Webhook 地址' : '回调地址'}
            hint={
              form.type === 'feishu'
                ? '飞书群 → 设置 → 群机器人 → 添加「自定义机器人」后得到的地址'
                : 'PGM 会向此地址 POST JSON:event、level、title、message、time、host、count、delayed、data'
            }
            className="sm:col-span-2"
          >
            <Input value={form.url} onChange={(e) => setForm({ ...form, url: e.target.value })} placeholder="https://" spellCheck={false} />
          </Field>
          <Field
            label={form.type === 'feishu' ? '签名密钥(可选)' : '签名密钥(可选)'}
            hint={
              form.type === 'feishu'
                ? '机器人开启了「签名校验」时填写'
                : '填写后附带 X-PGM-Timestamp / X-PGM-Signature(HMAC-SHA256 十六进制,内容为 时间戳 + "." + 请求体)'
            }
            className="sm:col-span-2"
          >
            <Input value={form.secret ?? ''} onChange={(e) => setForm({ ...form, secret: e.target.value })} autoComplete="off" spellCheck={false} />
          </Field>
          <Field label="此通道的最低级别" hint="低于该级别的事件不发到这个通道">
            <Select value={form.min_level ?? 'info'} onValueChange={(v) => setForm({ ...form, min_level: v as NotifyLevel })} options={LEVELS} />
          </Field>
          <Field label="经 PGM 代理发送" hint="地址只有通过代理才能访问时打开(代理未运行时会重试)">
            <Switch checked={!!form.via_proxy} onCheckedChange={(v) => setForm({ ...form, via_proxy: v })} aria-label="经代理" />
          </Field>
        </div>
      </Dialog>
      {confirmNode}
    </div>
  )
}
