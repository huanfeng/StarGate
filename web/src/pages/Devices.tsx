import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Pencil, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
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
import { Segmented } from '../components/Segmented'
import { api, type DeviceItem, type DeviceMode, type MutateResp, type StatusData } from '../lib/api'
import { notifySaved, onError } from '../lib/notify'
import { useDirty } from '../lib/useDirty'

const MODES: { value: DeviceMode; label: string; hint: string }[] = [
  { value: 'proxy', label: '跟随分流', hint: '按代理模式与分流规则处理' },
  { value: 'global', label: '全局代理', hint: '除局域网外全部走代理' },
  { value: 'direct', label: '直连', hint: '不经过 PGM,直接转发' },
  { value: 'block', label: '禁止联网', hint: '阻断该设备的外网访问' },
]
const modeLabel = (m: DeviceMode) => MODES.find((x) => x.value === m)?.label ?? m
const modeTone = (m: DeviceMode) => (m === 'direct' ? 'success' : m === 'block' ? 'danger' : m === 'global' ? 'accent' : 'neutral')

const emptyDev: DeviceItem = { name: '', addr: '', mode: 'proxy', enabled: true }

export default function Devices() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const devices = useQuery({ queryKey: ['devices'], queryFn: () => api<DeviceItem[]>('/api/devices') })
  const status = useQuery({ queryKey: ['status'], queryFn: () => api<StatusData>('/api/status') })
  const [dlg, setDlg] = useState<{ open: boolean; index?: number }>({ open: false })
  const [form, setForm] = useState<DeviceItem>(emptyDev)
  const dirty = useDirty(form, dlg.open)
  const list = devices.data ?? []
  const defMode = status.data?.default_device_mode ?? 'proxy'

  const put = useMutation({
    mutationFn: (v: { devices: DeviceItem[]; default_mode: string }) => api<MutateResp>('/api/devices', { method: 'PUT', body: v }),
    onSuccess: (r) => {
      notifySaved(r, '访问控制已保存')
      setDlg({ open: false })
    },
    onError,
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['devices'] })
      qc.invalidateQueries({ queryKey: ['status'] })
    },
  })
  const commit = (next: DeviceItem[], mode = defMode) => put.mutate({ devices: next, default_mode: mode })

  return (
    <div className="mx-auto grid w-full max-w-4xl gap-4 p-4 md:p-6">
      <TopBar title="访问控制" />
      <Card className="grid gap-3 p-5">
        <div>
          <h2 className="font-semibold">未列出的设备</h2>
          <p className="mt-1 text-sm text-muted">
            {defMode === 'proxy' ? '所有把网关指向本机的设备都经过 PGM(按分流规则处理)。' : '白名单模式:只有下方列表中的设备经过 PGM,其余设备直接转发。'}
          </p>
        </div>
        <Segmented
          value={defMode}
          disabled={put.isPending}
          onChange={(m) => commit(list, m)}
          options={[
            ['proxy', '全部经过代理'],
            ['direct', '仅列表中的设备'],
          ]}
        />
      </Card>
      <Card className="grid gap-3 p-5">
        <div className="flex items-center justify-between gap-2">
          <div>
            <h2 className="font-semibold">设备</h2>
            <p className="mt-1 text-sm text-muted">按 IP 或网段指定设备的处理方式。建议在路由器上为这些设备设置静态 DHCP 分配。</p>
          </div>
          <Button
            size="sm"
            variant="primary"
            onClick={() => {
              setForm(emptyDev)
              setDlg({ open: true })
            }}
          >
            <Plus className="size-4" /> 添加设备
          </Button>
        </div>
        {list.length === 0 && <p className="py-6 text-center text-sm text-muted">{devices.isLoading ? '加载中…' : '暂无设备规则。'}</p>}
        <div className="grid gap-2">
          {list.map((d, i) => (
            <div key={d.id ?? i} className={cn('flex flex-wrap items-center gap-3 rounded-xl border border-border px-3 py-2.5', !d.enabled && 'opacity-60')}>
              <div className="min-w-[13rem] flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{d.name || d.addr}</span>
                  <Badge tone={modeTone(d.mode)}>{modeLabel(d.mode)}</Badge>
                </div>
                <div className="mt-0.5 font-mono text-xs text-muted">{d.addr}</div>
              </div>
              <div className="flex items-center gap-1">
                <Switch
                  checked={d.enabled}
                  aria-label="启用"
                  disabled={put.isPending}
                  onCheckedChange={(v) => commit(list.map((x, j) => (j === i ? { ...x, enabled: v } : x)))}
                />
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label="编辑设备"
                  tooltip="编辑"
                  onClick={() => {
                    setForm(d)
                    setDlg({ open: true, index: i })
                  }}
                >
                  <Pencil className="size-4" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label="删除设备"
                  tooltip="删除"
                  onClick={async () => {
                    if (await ask({ title: '删除设备', body: `确定删除「${d.name || d.addr}」?`, danger: true, confirmLabel: '删除' }))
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
        title={dlg.index !== undefined ? '编辑设备' : '添加设备'}
        dirty={dirty}
        busy={put.isPending}
        footer={
          <Button
            variant="primary"
            loading={put.isPending}
            disabled={!form.addr.trim()}
            onClick={() => {
              const next = [...list]
              if (dlg.index !== undefined) next[dlg.index] = form
              else next.push(form)
              commit(next)
            }}
          >
            保存
          </Button>
        }
      >
        <div className="grid gap-4">
          <Field label="名称">
            <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} placeholder="如 客厅电视" />
          </Field>
          <Field label="IP 或网段" required hint="如 192.168.1.50、192.168.1.64/28;IPv6 透明代理时也可填 IPv6 地址">
            <Input value={form.addr} onChange={(e) => setForm({ ...form, addr: e.target.value })} spellCheck={false} />
          </Field>
          <Field label="处理方式">
            <Select value={form.mode} onValueChange={(v) => setForm({ ...form, mode: v as DeviceMode })} options={MODES} />
          </Field>
        </div>
      </Dialog>
      {confirmNode}
    </div>
  )
}
