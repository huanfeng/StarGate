import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowDown, ArrowUp, CheckCircle2, CircleAlert, Globe, Loader2, Play, RotateCw, XCircle } from 'lucide-react'
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Link } from 'react-router-dom'
import { StatusDot } from '../components/StatusDot'
import { Segmented } from '../components/Segmented'
import { Badge } from '../shared/ui/badge'
import { Button } from '../shared/ui/button'
import { Card } from '../shared/ui/card'
import { Select } from '../shared/ui/select'
import { Switch } from '../shared/ui/switch'
import { TopBar } from '../shared/TopBar'
import {
  api,
  formatBytes,
  formatSpeed,
  latencyTone,
  MODE_HINT,
  MODE_LABEL,
  SYS_PROXY_MODES,
  type CheckItem,
  type CheckResult,
  type GroupItem,
  type InboundItem,
  type NodeItem,
  type DoctorCheck,
  type MutateResp,
  type ProxyMode,
  type StatsData,
  type StatusData,
  type SysProxyMode,
} from '../lib/api'
import { notifySaved, onError } from '../lib/notify'
import { RichSelect } from '../components/RichSelect'
import { useNodeLabel, useNodeRich } from '../lib/nodeLabel'

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-4 py-2 text-sm">
      <span className="shrink-0 text-muted">{label}</span>
      <span className="flex min-w-0 items-center gap-2 truncate">{children}</span>
    </div>
  )
}

/** 轮询统计,用两次采样的差值算实时速度 */
function useTraffic(enabled: boolean) {
  const stats = useQuery({ queryKey: ['stats'], queryFn: () => api<StatsData>('/api/stats'), refetchInterval: 2000, enabled })
  const prev = useRef<StatsData | null>(null)
  const [speed, setSpeed] = useState({ pu: 0, pd: 0, du: 0, dd: 0 })
  useEffect(() => {
    const cur = stats.data
    if (!cur) return
    const p = prev.current
    if (p && cur.time > p.time) {
      const dt = (cur.time - p.time) / 1000
      const rate = (a: number, b: number) => Math.max(0, (a - b) / dt)
      setSpeed({
        pu: rate(cur.proxy.up, p.proxy.up),
        pd: rate(cur.proxy.down, p.proxy.down),
        du: rate(cur.direct.up, p.direct.up),
        dd: rate(cur.direct.down, p.direct.down),
      })
    }
    prev.current = cur
  }, [stats.data])
  return { stats: stats.data, speed }
}

function SpeedTile({ label, up, down, totalUp, totalDown }: { label: string; up: number; down: number; totalUp: number; totalDown: number }) {
  return (
    <div className="rounded-xl border border-border p-4">
      <div className="text-sm text-muted">{label}</div>
      <div className="mt-2 grid grid-cols-2 gap-2">
        <div>
          <div className="flex items-center gap-1 text-lg font-semibold tabular-nums">
            <ArrowUp className="size-4 text-accent" />
            {formatSpeed(up)}
          </div>
          <div className="text-xs text-muted">累计 {formatBytes(totalUp)}</div>
        </div>
        <div>
          <div className="flex items-center gap-1 text-lg font-semibold tabular-nums">
            <ArrowDown className="size-4 text-success" />
            {formatSpeed(down)}
          </div>
          <div className="text-xs text-muted">累计 {formatBytes(totalDown)}</div>
        </div>
      </div>
    </div>
  )
}

const SYS_STATE: Record<string, string> = {
  on: '已指向 PGM',
  off: '未设置',
  other: '指向其他程序',
  unsupported: '当前系统不支持自动设置',
}

/** 客户端模式: 系统代理的当前状态与设置方式 */
function SysProxyRow({ s, pending, onChange }: { s?: StatusData; pending: boolean; onChange: (v: { mode: SysProxyMode; inbound?: string }) => void }) {
  const inbounds = useQuery({ queryKey: ['inbounds'], queryFn: () => api<InboundItem[]>('/api/inbounds') })
  const state = s?.service.system_proxy ?? 'off'
  const value = s?.system_proxy_mode ?? 'set'
  return (
    <div className="grid gap-1.5 py-2">
      <div className="flex items-center justify-between gap-3 text-sm">
        <span className="text-muted">系统代理</span>
        <span className="flex items-center gap-1.5">
          <StatusDot on={state === 'on'} />
          {SYS_STATE[state]}
          {state === 'on' && s?.service.proxy_addr ? ` (${s.service.proxy_addr})` : ''}
        </span>
      </div>
      {state !== 'unsupported' && (
        <>
          <Segmented
            size="sm"
            value={value}
            disabled={pending}
            onChange={(m) => onChange({ mode: m })}
            options={SYS_PROXY_MODES.map((m) => [m.value, m.label] as const)}
          />
          <p className="text-xs text-muted">{SYS_PROXY_MODES.find((m) => m.value === value)?.hint}</p>
          <div className="flex items-center justify-between gap-3 text-sm">
            <span className="text-muted">系统代理入口</span>
            <div className="w-56">
              <Select
                value={s?.sys_proxy_inbound?.id ?? ''}
                disabled={pending}
                onValueChange={(id) => onChange({ mode: value, inbound: id })}
                options={(inbounds.data ?? [])
                  .filter((x) => x.enabled && x.protocol !== 'socks')
                  .map((x) => ({ value: x.id ?? '', label: x.name, hint: `${x.listen}:${x.port}` }))}
              />
            </div>
          </div>
          {s?.sys_proxy_inbound ? (
            <p className="text-xs text-muted">
              系统代理只是把 Windows 的代理设置指向这个入口({s.sys_proxy_inbound.addr}
              ),真正接入的是它,并按它的出口设置转发。关闭系统代理不会关闭该端口。该入口不能在
              <Link to="/inbounds" className="text-accent">
                代理入站
              </Link>
              里删除或停用。
            </p>
          ) : (
            <p className="text-xs text-warning">
              没有可用的 SOCKS5+HTTP / HTTP 入站,系统代理无法设置。请到
              <Link to="/inbounds" className="text-accent">
                代理入站
              </Link>
              添加或启用一个。
            </p>
          )}
        </>
      )}
    </div>
  )
}

export default function Dashboard() {
  const qc = useQueryClient()
  const status = useQuery({ queryKey: ['status'], queryFn: () => api<StatusData>('/api/status'), refetchInterval: 3000 })
  const s = status.data
  const running = !!s?.service.running
  const { stats, speed } = useTraffic(running)
  const doctor = useQuery({ queryKey: ['doctor'], queryFn: () => api<DoctorCheck[]>('/api/doctor'), enabled: false })
  const client = s?.run_mode === 'client'
  const proxyName = client ? '代理' : '透明代理'
  const invalidate = () => qc.invalidateQueries({ queryKey: ['status'] })
  const toggle = useMutation({
    mutationFn: (on: boolean) => api(on ? '/api/proxy/enable' : '/api/proxy/disable', { method: 'POST' }),
    onSuccess: (_d, on) => toast.success(on ? `${proxyName}已启动` : `${proxyName}已停止`),
    onError,
    onSettled: invalidate,
  })
  const restart = useMutation({
    mutationFn: () => api('/api/proxy/restart', { method: 'POST' }),
    onSuccess: () => toast.success('已重启'),
    onError,
    onSettled: invalidate,
  })
  const setMode = useMutation({
    mutationFn: (mode: ProxyMode) => api<MutateResp>('/api/mode', { method: 'PUT', body: { mode } }),
    onSuccess: (r, m) => notifySaved(r, `代理模式已改为「${MODE_LABEL[m]}」`),
    onError,
    onSettled: invalidate,
  })
  const setSysProxy = useMutation({
    mutationFn: (v: { mode: SysProxyMode; inbound?: string }) => api('/api/system-proxy', { method: 'PUT', body: v }),
    onSuccess: (_d, v) => toast.success(v.inbound ? '系统代理入口已更换' : `系统代理: ${SYS_PROXY_MODES.find((x) => x.value === v.mode)?.label}`),
    onError,
    onSettled: invalidate,
  })
  const setTun = useMutation({
    mutationFn: (enabled: boolean) => api('/api/tun', { method: 'PUT', body: { enabled } }),
    onSuccess: (_d, on) => toast.success(on ? 'TUN 模式已开启' : 'TUN 模式已关闭'),
    onError,
    onSettled: invalidate,
  })
  const elevate = useMutation({
    mutationFn: () => api('/api/system/elevate', { method: 'POST' }),
    onSuccess: () => toast.success('正在以管理员身份重新启动,请在弹出的提示中确认;页面稍后刷新即可'),
    onError,
  })
  const mode = s?.proxy_mode ?? 'rule'
  const noOutbound = !!s && !s.active_node && !s.active_group && mode !== 'direct'

  return (
    <div className="mx-auto grid w-full max-w-5xl gap-4 p-4 md:p-6">
      <TopBar
        title="仪表盘"
        desc={
          client
            ? '客户端模式:本机应用通过系统代理(或代理入站端口)经 Xray 按分流规则直连或代理。'
            : '本机作为旁路网关:把客户端的默认网关指向本机后,流量经 Xray 按分流规则直连或代理。'
        }
      />
      <Card className="grid gap-4 p-5">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <div className="flex items-center gap-2 text-lg font-semibold">
              <StatusDot on={running} /> {proxyName} {running ? '运行中' : '未启用'}
            </div>
            <p className="mt-1 text-sm text-muted">
              {noOutbound
                ? '请先在「节点」中添加并选择一个全局节点或节点组。'
                : client
                  ? '开启后,使用系统代理或代理入站端口的应用流量将经过 Xray。'
                  : '开启后,指向本机网关的客户端流量将被接管。'}
            </p>
          </div>
          <div className="flex items-center gap-3">
            {running && (
              <Button size="sm" tooltip="重新生成配置并重启 Xray" loading={restart.isPending} onClick={() => restart.mutate()}>
                <RotateCw className="size-4" /> 重启
              </Button>
            )}
            <Switch
              checked={running}
              disabled={toggle.isPending || (noOutbound && !running)}
              onCheckedChange={(v) => toggle.mutate(v)}
              aria-label={`${proxyName}开关`}
            />
          </div>
        </div>
        <div className="grid gap-2">
          <Segmented
            value={mode}
            disabled={setMode.isPending}
            onChange={(m) => setMode.mutate(m)}
            options={(Object.keys(MODE_LABEL) as ProxyMode[]).map((k) => [k, MODE_LABEL[k]] as const)}
          />
          <p className="text-xs text-muted">{MODE_HINT[mode]}</p>
        </div>
        {(s?.service.warnings ?? []).map((w) => (
          <div key={w} className="flex items-start gap-2 rounded-xl bg-warning-soft px-3 py-2 text-sm text-warning">
            <CircleAlert className="mt-0.5 size-4 shrink-0" />
            <span className="break-all">{w}</span>
          </div>
        ))}
        {s?.service.last_error && (
          <div className="flex items-start gap-2 rounded-xl bg-danger-soft px-3 py-2 text-sm text-danger">
            <CircleAlert className="mt-0.5 size-4 shrink-0" />
            <span className="break-all">{s.service.last_error}</span>
          </div>
        )}
      </Card>

      {running && stats && (
        <div className="grid gap-4 md:grid-cols-2">
          <SpeedTile label="代理" up={speed.pu} down={speed.pd} totalUp={stats.proxy.up} totalDown={stats.proxy.down} />
          <SpeedTile label="直连" up={speed.du} down={speed.dd} totalUp={stats.direct.up} totalDown={stats.direct.down} />
        </div>
      )}

      <div className="grid gap-4 md:grid-cols-2">
        <Card className="p-5">
          <h2 className="mb-1 font-semibold">出口</h2>
          <div className="divide-y divide-border">
            <div className="grid gap-1.5 py-2">
              <span className="text-sm text-muted">全局出口</span>
              <OutboundPicker active={s?.active_group ? `group:${s.active_group.id}` : (s?.active_node?.id ?? '')} />
            </div>
            {s?.active_group?.current && (
              <Row label="当前实际使用">
                <span className="text-right">{s.active_group.current}</span>
              </Row>
            )}
            <Row label="节点 / 订阅 / 节点组">
              {s?.node_count ?? 0} / {s?.sub_count ?? 0} / {s?.group_count ?? 0}
            </Row>
            <Row label="自定义规则">
              <Link to="/rules" className="text-accent">
                {s?.rule_count ?? 0} 条
              </Link>
            </Row>
            {!client && (
              <Row label="访问控制">
                <Link to="/devices" className="text-accent">
                  {s?.default_device_mode === 'direct' ? '白名单模式' : '全部设备'} · {s?.device_count ?? 0} 台设备
                </Link>
              </Row>
            )}
          </div>
        </Card>
        <Card className="p-5">
          <h2 className="mb-1 font-semibold">运行状态</h2>
          <div className="divide-y divide-border">
            {client ? (
              <>
                <Row label="Xray">
                  <StatusDot on={!!s?.service.xray_listening} /> {s?.service.xray_listening ? '运行中' : '未运行'}
                </Row>
                <SysProxyRow s={s} pending={setSysProxy.isPending} onChange={(v) => setSysProxy.mutate(v)} />
                <div className="grid gap-1.5 py-2">
                  <div className="flex items-center justify-between gap-3 text-sm">
                    <span className="text-muted">TUN 模式</span>
                    <Switch
                      checked={!!s?.service.tun || !!s?.tun}
                      disabled={setTun.isPending || (!s?.service.elevated && !s?.service.tun && !s?.tun)}
                      onCheckedChange={(v) => setTun.mutate(v)}
                      aria-label="TUN 模式开关"
                    />
                  </div>
                  {s && !s.service.elevated ? (
                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted">
                      <span>TUN 需要管理员权限,当前未提权。</span>
                      <Button size="sm" loading={elevate.isPending} onClick={() => elevate.mutate()}>
                        以管理员身份重新启动
                      </Button>
                    </div>
                  ) : (
                    <p className="text-xs text-muted">
                      接管本机所有程序的流量(含 UWP、WSL 等不遵守系统代理的程序)。与系统代理互不冲突:两者都开时,遵守系统代理的程序走本机代理端口,其余走
                      TUN,分流规则相同。
                    </p>
                  )}
                </div>
              </>
            ) : (
              <>
                <Row label="Xray 监听">
                  <StatusDot on={!!s?.service.xray_listening} /> {s?.service.xray_listening ? `端口 ${s.tproxy_port}` : '未监听'}
                </Row>
                <Row label="拦截规则">
                  <StatusDot on={!!s?.service.rules_loaded} /> {s?.service.rules_loaded ? '已加载' : '未加载'}
                </Row>
                <Row label="DNS 劫持">{s?.dns_hijack ? '开启' : '关闭'}</Row>
              </>
            )}
            <Row label="代理入站">
              <Link to="/inbounds" className="text-accent">
                {s?.inbound_ports.length ? `端口 ${s.inbound_ports.join(', ')}` : '未开启'}
              </Link>
            </Row>
            <Row label="版本">{s?.version ?? '-'}</Row>
          </div>
        </Card>
      </div>

      <Connectivity />

      {running && stats && stats.outbounds.length > 0 && (
        <Card className="p-5">
          <h2 className="mb-2 font-semibold">出口流量</h2>
          <div className="divide-y divide-border">
            {stats.outbounds.map((o) => (
              <div key={o.tag} className="flex items-center justify-between gap-3 py-2 text-sm">
                <span className="flex min-w-0 items-center gap-2">
                  <Badge tone={o.kind === 'node' ? 'accent' : o.kind === 'direct' ? 'success' : o.kind === 'block' ? 'danger' : 'neutral'}>
                    {o.kind === 'node' ? '节点' : o.name}
                  </Badge>
                  {o.kind === 'node' && o.sub && <Badge tone="accent">{o.sub}</Badge>}
                  {o.kind === 'node' && <span className="break-all">{o.name}</span>}
                </span>
                <span className="shrink-0 tabular-nums text-muted">
                  ↑ {formatBytes(o.up)} · ↓ {formatBytes(o.down)}
                </span>
              </div>
            ))}
          </div>
        </Card>
      )}

      <Card className="p-5">
        <div className="mb-2 flex items-center justify-between">
          <h2 className="font-semibold">环境检查</h2>
          <Button size="sm" loading={doctor.isFetching} onClick={() => doctor.refetch()}>
            <Play className="size-3.5" /> 运行检查
          </Button>
        </div>
        {doctor.data ? (
          <ul className="divide-y divide-border">
            {doctor.data.map((c) => (
              <li key={c.name} className="flex items-start gap-3 py-2 text-sm">
                {c.status === 'ok' ? (
                  <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" />
                ) : c.status === 'warn' ? (
                  <CircleAlert className="mt-0.5 size-4 shrink-0 text-warning" />
                ) : (
                  <XCircle className="mt-0.5 size-4 shrink-0 text-danger" />
                )}
                <span className="w-40 shrink-0 font-medium">{c.name}</span>
                <span className="min-w-0 break-all text-muted">{c.detail}</span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-muted">检测转发、nftables、Xray、geodata 与 DNS。</p>
        )}
      </Card>
    </div>
  )
}

/** 全局出口选择:节点组 + 节点,选择后立即生效 */
function OutboundPicker({ active }: { active: string }) {
  const qc = useQueryClient()
  const nodes = useQuery({ queryKey: ['nodes'], queryFn: () => api<NodeItem[]>('/api/nodes') })
  const groups = useQuery({ queryKey: ['groups'], queryFn: () => api<GroupItem[]>('/api/groups') })
  const nl = useNodeLabel()
  const rich = useNodeRich()
  const pick = useMutation({
    mutationFn: (v: string) =>
      v.startsWith('group:')
        ? api<MutateResp>(`/api/groups/${v.slice(6)}/select`, { method: 'POST' })
        : api<MutateResp>(`/api/nodes/${v}/select`, { method: 'POST' }),
    onSuccess: (r) => notifySaved(r, '已切换出口'),
    onError,
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['status'] })
      qc.invalidateQueries({ queryKey: ['nodes'] })
      qc.invalidateQueries({ queryKey: ['groups'] })
    },
  })
  const options = [
    ...(groups.data ?? []).map((g) => ({
      value: `group:${g.id}`,
      label: (
        <span className="inline-flex items-center gap-1.5">
          <Badge tone="accent">节点组</Badge>
          {g.name}
        </span>
      ),
      text: `[节点组] ${g.name}`,
      hint: `${g.members.length} 个节点`,
    })),
    ...(nodes.data ?? []).filter((n) => !n.stale).map((n) => ({ value: n.id, label: rich(n, true), text: nl(n) })),
  ]
  if (!options.length)
    return (
      <Link to="/nodes" className="text-sm text-accent">
        还没有节点,去添加
      </Link>
    )
  return (
    <div className="flex items-center gap-2">
      <RichSelect
        className="min-w-0 flex-1"
        value={active}
        placeholder="选择节点或节点组"
        disabled={pick.isPending}
        onValueChange={(v) => v !== active && pick.mutate(v)}
        options={options}
      />
      {pick.isPending && <Loader2 className="size-4 shrink-0 animate-spin text-muted" />}
    </div>
  )
}

/** 连通性检测:每项单独显示检测方式,可单独或全部检测 */
function Connectivity() {
  const items = useQuery({ queryKey: ['check-items'], queryFn: () => api<{ items: CheckItem[]; running: boolean }>('/api/check') })
  const [res, setRes] = useState<Record<string, CheckResult>>({})
  const [busy, setBusy] = useState<Set<string>>(new Set())
  const run = useCallback(async (id: string) => {
    setBusy((b) => new Set(b).add(id))
    try {
      const r = await api<CheckResult>('/api/check', { method: 'POST', body: { id } })
      setRes((m) => ({ ...m, [id]: r }))
    } catch (e) {
      setRes((m) => ({ ...m, [id]: { id, error: e instanceof Error ? e.message : '检测失败' } }))
    } finally {
      setBusy((b) => {
        const n = new Set(b)
        n.delete(id)
        return n
      })
    }
  }, [])
  const list = items.data?.items ?? []
  const groups = [...new Set(list.map((i) => i.group))]
  return (
    <Card className="p-5">
      <div className="mb-3 flex items-center justify-between gap-2">
        <div>
          <h2 className="font-semibold">连通性检测</h2>
          <p className="mt-0.5 text-xs text-muted">「代理」项经当前全局出口访问,「直连」项由网关本机直接访问。</p>
        </div>
        <Button size="sm" loading={busy.size > 0} onClick={() => list.forEach((i) => run(i.id))}>
          <Globe className="size-4" /> 全部检测
        </Button>
      </div>
      <div className="grid gap-4">
        {groups.map((g) => (
          <div key={g} className="grid gap-1">
            <div className="text-xs font-medium text-muted">{g}</div>
            <div className="divide-y divide-border rounded-xl border border-border">
              {list
                .filter((i) => i.group === g)
                .map((i) => {
                  const r = res[i.id]
                  const loading = busy.has(i.id)
                  const ok = r && !r.error
                  return (
                    <div key={i.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5">
                      <span className="shrink-0">
                        {loading ? (
                          <Loader2 className="size-4 animate-spin text-muted" />
                        ) : !r ? (
                          <span className="block size-4 rounded-full border-2 border-border" />
                        ) : ok ? (
                          <CheckCircle2 className="size-4 text-success" />
                        ) : (
                          <XCircle className="size-4 text-danger" />
                        )}
                      </span>
                      <div className="min-w-[12rem] flex-1">
                        <div className="text-sm font-medium">{i.name}</div>
                        <div className="text-xs leading-snug text-muted">{i.method}</div>
                      </div>
                      <div className="flex items-center gap-2">
                        {r && (
                          <span className="flex max-w-72 flex-wrap items-center justify-end gap-1.5">
                            {r.detail && <span className="text-xs text-muted">{r.detail}</span>}
                            <Badge tone={ok ? latencyTone(r.ms ?? 0) : 'danger'} className="max-w-52 truncate">
                              {ok ? `${r.ms} ms` : r.error}
                            </Badge>
                          </span>
                        )}
                        <Button size="sm" variant="ghost" disabled={loading} onClick={() => run(i.id)}>
                          检测
                        </Button>
                      </div>
                    </div>
                  )
                })}
            </div>
          </div>
        ))}
      </div>
    </Card>
  )
}
