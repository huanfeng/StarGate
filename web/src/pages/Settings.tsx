import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Archive,
  BellRing,
  FileDown,
  FileUp,
  Gauge,
  Globe,
  Layers,
  Network,
  Route,
  SlidersHorizontal,
  UserRound,
  Waypoints,
  Wrench,
  type LucideIcon,
} from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Badge, Button, Card, useConfirm, Input, Textarea, Field, Select, Switch, TopBar, cn } from '@star/ui'
import { api, SYS_PROXY_MODES, type InboundItem, type MutateResp, type SettingsData } from '../lib/api'
import { notifySaved, onError } from '../lib/notify'
import NotifySettings from './NotifySettings'

function Toggle({
  label,
  hint,
  checked,
  onChange,
  disabled,
}: {
  label: string
  hint?: string
  checked: boolean
  onChange: (v: boolean) => void
  disabled?: boolean
}) {
  return (
    <label className="flex min-w-0 items-center justify-between gap-3 rounded-xl border border-border px-3 py-2 text-sm">
      <span className="min-w-0 break-all">
        {label}
        {hint && <span className="block text-xs text-muted">{hint}</span>}
      </span>
      <Switch className="shrink-0" checked={checked} disabled={disabled} onCheckedChange={onChange} />
    </label>
  )
}

/** 设置卡片:图标 + 标题 + 说明,下面是两列字段;id 供左侧子导航定位 */
function Section({ id, icon: Icon, title, desc, children }: { id: string; icon: LucideIcon; title: string; desc?: string; children: ReactNode }) {
  return (
    <Card id={`sec-${id}`} className="scroll-mt-20 p-0">
      <div className={cn('flex items-start gap-3 px-5 py-4', children && 'border-b border-border')}>
        <span className="grid size-10 shrink-0 place-items-center rounded-xl bg-accent-soft text-accent">
          <Icon className="size-5" />
        </span>
        <div className="min-w-0">
          <h2 className="font-semibold">{title}</h2>
          {desc && <p className="mt-0.5 text-sm text-muted">{desc}</p>}
        </div>
      </div>
      {children && <div className="grid gap-4 p-5 md:grid-cols-2 [&>*]:min-w-0">{children}</div>}
    </Card>
  )
}

type NavItem = { id: string; label: string; icon: LucideIcon }

/** 左侧子导航:点击滚动到对应卡片,滚动时高亮当前卡片 */
function SubNav({ items }: { items: NavItem[] }) {
  const [active, setActive] = useState(items[0]?.id ?? '')
  const key = items.map((i) => i.id).join(',')
  useEffect(() => {
    const els = items.map((i) => document.getElementById(`sec-${i.id}`)).filter((e): e is HTMLElement => !!e)
    const io = new IntersectionObserver(
      (entries) => {
        const top = entries.filter((e) => e.isIntersecting).sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top)[0]
        if (top) setActive(top.target.id.replace('sec-', ''))
      },
      { rootMargin: '-80px 0px -60% 0px' },
    )
    els.forEach((e) => io.observe(e))
    return () => io.disconnect()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key])
  return (
    <nav className="hidden lg:sticky lg:top-6 lg:block lg:self-start">
      <ul className="grid gap-1">
        {items.map((i) => (
          <li key={i.id}>
            <button
              type="button"
              onClick={() => {
                setActive(i.id)
                document.getElementById(`sec-${i.id}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
              }}
              className={cn(
                'flex w-full items-center gap-3 rounded-xl px-3 py-2 text-left text-sm font-medium transition-colors',
                active === i.id ? 'bg-accent-soft text-accent' : 'text-muted hover:bg-surface-hover hover:text-text',
              )}
            >
              <i.icon className="size-[18px]" />
              {i.label}
            </button>
          </li>
        ))}
      </ul>
    </nav>
  )
}

function ProxySettings() {
  const qc = useQueryClient()
  const q = useQuery({ queryKey: ['settings'], queryFn: () => api<SettingsData>('/api/settings') })
  const inbounds = useQuery({ queryKey: ['inbounds'], queryFn: () => api<InboundItem[]>('/api/inbounds') })
  const [f, setF] = useState<SettingsData | null>(null)
  const [base, setBase] = useState<SettingsData | null>(null) // as last loaded / saved
  const [bypass, setBypass] = useState('')
  const [baseBypass, setBaseBypass] = useState('')
  const dirty = !!f && !!base && (JSON.stringify(f) !== JSON.stringify(base) || bypass !== baseBypass)
  const dirtyRef = useRef(false)
  dirtyRef.current = dirty
  useEffect(() => {
    if (q.data && !dirtyRef.current) {
      setF(q.data)
      setBase(q.data)
      setBypass(q.data.extra_bypass.join('\n'))
      setBaseBypass(q.data.extra_bypass.join('\n'))
    }
  }, [q.data])
  /** 立即生效的操作:成功后只同步这些字段,不动用户尚未保存的其他修改 */
  const applyNow = (patch: Partial<SettingsData>) => {
    setF((x) => (x ? { ...x, ...patch } : x))
    setBase((x) => (x ? { ...x, ...patch } : x))
    qc.invalidateQueries({ queryKey: ['status'] })
  }
  const sysProxy = useMutation({
    mutationFn: (v: { mode: SettingsData['system_proxy']; inbound?: string }) => api('/api/system-proxy', { method: 'PUT', body: v }),
    onSuccess: (_d, v) => {
      applyNow({ system_proxy: v.mode, ...(v.inbound ? { sys_proxy_inbound: v.inbound } : {}) })
      toast.success('系统代理已更新')
    },
    onError,
  })
  const tunNow = useMutation({
    mutationFn: (enabled: boolean) => api('/api/tun', { method: 'PUT', body: { enabled } }),
    onSuccess: (_d, on) => {
      applyNow({ tun: on })
      toast.success(on ? 'TUN 模式已开启' : 'TUN 模式已关闭')
    },
    onError,
  })
  const save = useMutation({
    mutationFn: () =>
      api<MutateResp>('/api/settings', {
        method: 'PUT',
        body: {
          ...f,
          extra_bypass: bypass
            .split('\n')
            .map((s) => s.trim())
            .filter(Boolean),
        },
      }),
    onSuccess: (r) => {
      setBase(f)
      setBaseBypass(bypass)
      notifySaved(r, '设置已保存')
    },
    onError,
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['settings'] })
      qc.invalidateQueries({ queryKey: ['status'] })
    },
  })
  if (!f) return null
  const set = (patch: Partial<SettingsData>) => setF({ ...f, ...patch })
  const client = f.run_mode === 'client'
  const nav: NavItem[] = [
    { id: 'mode', label: '运行模式', icon: Route },
    ...(client ? [{ id: 'sysproxy', label: '系统代理', icon: Globe }] : []),
    { id: 'dns', label: 'DNS', icon: Waypoints },
    ...(!client ? [{ id: 'ipv6', label: 'IPv6', icon: Network }] : []),
    ...(client ? [{ id: 'tun', label: 'TUN 模式', icon: Layers }] : []),
    { id: 'behavior', label: '代理行为', icon: SlidersHorizontal },
    { id: 'speed', label: '测速', icon: Gauge },
    { id: 'advanced', label: '高级', icon: Wrench },
    { id: 'notify', label: '通知', icon: BellRing },
    { id: 'backup', label: '备份与恢复', icon: Archive },
    ...(!client ? [{ id: 'access', label: '访问端口', icon: Globe }] : []),
    { id: 'account', label: '管理员账号', icon: UserRound },
  ]
  return (
    <div className="grid gap-6 lg:grid-cols-[13rem_minmax(0,1fr)]">
      <SubNav items={nav} />
      <div className="grid min-w-0 gap-6">
        <TopBar
          title="设置"
          desc="带「立即生效」的项目改动后马上执行,不需要保存;其余项目修改后点右上角「保存设置」,再按提示「应用」才会作用到运行中的代理。"
          actions={
            <div className="flex items-center gap-2">
              {dirty && <Badge tone="warning">有未保存的更改</Badge>}
              <Button
                size="sm"
                variant="ghost"
                disabled={!dirty || save.isPending}
                onClick={() => {
                  setF(base)
                  setBypass(baseBypass)
                }}
              >
                还原
              </Button>
              <Button size="sm" variant="primary" loading={save.isPending} disabled={!dirty} onClick={() => save.mutate()}>
                保存设置
              </Button>
            </div>
          }
        />
        <Section
          id="mode"
          icon={Route}
          title="运行模式"
          desc={
            f.client_only
              ? '当前系统仅支持客户端模式:本机应用通过系统代理或代理入站端口使用代理。'
              : '网关模式接管局域网客户端的流量(TPROXY);客户端模式只为本机提供 SOCKS/HTTP 代理,类似 v2rayN。切换后需应用配置。'
          }
        >
          {!f.client_only && (
            <Field label="运行模式">
              <Select
                value={f.run_mode}
                onValueChange={(v) => set({ run_mode: v as SettingsData['run_mode'] })}
                options={[
                  { value: 'gateway', label: '旁路网关(透明代理)', hint: '局域网设备把网关指向本机即可使用' },
                  { value: 'client', label: '客户端', hint: '本机代理端口 + 系统代理,不修改防火墙与路由' },
                ]}
              />
            </Field>
          )}
        </Section>
        {client && (
          <Section id="sysproxy" icon={Globe} title="系统代理" desc="让 Windows 的系统代理指向本机代理入站。模式与入口立即生效;例外列表修改后需保存并应用。">
            <Field
              label="系统代理(立即生效)"
              hint={
                f.system_proxy_supported ? '让 Windows 系统代理指向下方选择的「系统代理入口」' : '当前系统不支持自动设置系统代理,请在应用中手动配置代理入站端口'
              }
            >
              <Select
                value={f.system_proxy}
                disabled={!f.system_proxy_supported}
                onValueChange={(v) => sysProxy.mutate({ mode: v as SettingsData['system_proxy'] })}
                options={SYS_PROXY_MODES.map((m) => ({ value: m.value, label: m.label, hint: m.hint }))}
              />
            </Field>
            <Field label="系统代理入口(立即生效)" hint="系统代理(以及用环境变量的程序)接入的本机代理端口;被选中的入站不能在「代理入站」里删除或停用">
              <Select
                value={f.sys_proxy_inbound}
                onValueChange={(v) => sysProxy.mutate({ mode: f.system_proxy, inbound: v })}
                options={(inbounds.data ?? [])
                  .filter((x) => x.enabled && x.protocol !== 'socks')
                  .map((x) => ({ value: x.id ?? '', label: x.name, hint: `${x.listen}:${x.port}` }))}
              />
            </Field>
            {f.system_proxy_supported && (
              <div className="grid gap-2 md:col-span-2">
                <Toggle
                  label="例外:本机地址(内置)"
                  hint={f.sys_proxy_loopback_list}
                  checked={f.sys_proxy_loopback}
                  onChange={(v) => set({ sys_proxy_loopback: v })}
                />
                <Toggle label="例外:局域网地址(内置)" hint={f.sys_proxy_lan_list} checked={f.sys_proxy_lan} onChange={(v) => set({ sys_proxy_lan: v })} />
                <Field label="例外:自定义" hint="追加到上面的内置例外之后(不会替换它们);分号分隔,支持 * 通配,如 *.example.com;10.8.*">
                  <Textarea rows={2} value={f.sys_proxy_bypass} onChange={(e) => set({ sys_proxy_bypass: e.target.value })} spellCheck={false} />
                </Field>
              </div>
            )}
          </Section>
        )}
        <Section id="dns" icon={Waypoints} title="DNS" desc="国内域名用国内 DNS 解析;需要代理的域名经代理用远程 DNS 解析,避免 DNS 污染。">
          <Field label="国内 DNS" hint="如 223.5.5.5、路由器或 SmartDNS 地址;也支持 https://223.5.5.5/dns-query">
            <Input value={f.dns} onChange={(e) => set({ dns: e.target.value })} spellCheck={false} />
          </Field>
          <Field label="远程 DNS" hint="经代理查询,如 https://1.1.1.1/dns-query、tcp://8.8.8.8;建议用 IP 形式">
            <Input value={f.remote_dns} onChange={(e) => set({ remote_dns: e.target.value })} spellCheck={false} />
          </Field>
          {!client && (
            <Toggle
              label="DNS 劫持"
              hint="接管经过网关和发往网关的 DNS 查询(端口 53),由 Xray 分流解析"
              checked={f.dns_hijack}
              onChange={(v) => set({ dns_hijack: v })}
            />
          )}
        </Section>
        {!client && (
          <Section
            id="ipv6"
            icon={Network}
            title="IPv6"
            desc="旁路网关的客户端 IPv6 默认路由通常指向主路由,IPv6 流量不会经过本机。默认只代理 IPv4,并让被代理的域名只返回 IPv4 地址,保证这些网站走代理。"
          >
            <Field label="IPv6 处理方式" className="md:col-span-2">
              <Select
                value={f.ipv6_mode}
                onValueChange={(v) => set({ ipv6_mode: v as SettingsData['ipv6_mode'] })}
                options={[
                  { value: 'ipv4', label: '仅代理 IPv4(推荐)', hint: '代理域名不返回 IPv6 地址;国内网站仍可走 IPv6 直连。需客户端使用本机(或经本机)的 DNS' },
                  { value: 'tproxy', label: 'IPv6 透明代理', hint: '拦截经过本机的 IPv6 流量并按规则分流;需让客户端的 IPv6 网关指向本机(可开启下方路由宣告)' },
                  { value: 'off', label: '不处理', hint: '不过滤 IPv6 解析结果,客户端可能经 IPv6 绕过代理' },
                ]}
              />
            </Field>
            {f.ipv6_mode === 'tproxy' && (
              <>
                <Toggle
                  label="宣告为 IPv6 默认路由器"
                  hint="本机发送高优先级路由通告(RA),客户端的 IPv6 流量改走本机;地址仍由主路由分配。停止代理时自动撤回"
                  checked={f.ipv6_ra}
                  onChange={(v) => set({ ipv6_ra: v })}
                />
                <Field
                  label="局域网网卡"
                  hint={`留空自动识别(当前 ${f.detected_interface || '未识别'});本地 IPv6 前缀:${f.lan_prefixes6?.length ? f.lan_prefixes6.join('、') : '无'}`}
                >
                  <Input value={f.interface} onChange={(e) => set({ interface: e.target.value })} placeholder={f.detected_interface} spellCheck={false} />
                </Field>
              </>
            )}
          </Section>
        )}
        {client && (
          <Section
            id="tun"
            icon={Layers}
            title="TUN 模式"
            desc="用虚拟网卡接管本机所有程序的流量(包括不支持代理设置的程序),由 Xray 原生实现。需要管理员权限,Windows 还需要 wintun.dll(安装 Xray 时已一并安装)。"
          >
            {f.client_only && (
              <Toggle
                label="总是以管理员身份运行"
                hint={
                  (f.elevated ? '当前已是管理员。' : '当前不是管理员,保存后重启 StarGate 会弹出一次 UAC 确认。') +
                  '开启后每次启动自动提权,开机自启改用「最高权限」计划任务(登录时不再弹 UAC),切换 TUN 不会再因权限失败'
                }
                checked={f.always_admin}
                onChange={(v) => set({ always_admin: v })}
              />
            )}
            <Toggle
              label="启用 TUN 模式(立即生效)"
              hint={
                f.elevated ? '已具备管理员权限' : '当前没有管理员权限,无法开启:请先在仪表盘点「以管理员身份重新启动」(或开启下面的「总是以管理员身份运行」)'
              }
              checked={f.tun}
              disabled={(!f.elevated && !f.tun) || tunNow.isPending}
              onChange={(v) => tunNow.mutate(v)}
            />
            {f.tun && (
              <>
                <Toggle
                  label="严格防泄漏(Windows)"
                  hint="用系统防火墙(WFP)阻止 DNS 绕过 TUN。国内 DNS 需走 DoH 才能完整启用(223.5.5.5 / 223.6.6.6 会自动改用 DoH;其他明文 DNS 只启用基础防泄漏)。可能影响本机 DNS 服务、虚拟机 NAT 等"
                  checked={f.tun_strict}
                  onChange={(v) => set({ tun_strict: v })}
                />
                <Toggle
                  label="同时接管 IPv6"
                  hint="关闭时 IPv6 流量不进入 TUN;被代理的域名不会解析出 IPv6 地址,仍走代理"
                  checked={f.tun_ipv6}
                  onChange={(v) => set({ tun_ipv6: v })}
                />
              </>
            )}
          </Section>
        )}
        <Section id="behavior" icon={SlidersHorizontal} title="代理行为" desc="连接记录、UDP、QUIC 与广告过滤。">
          <Toggle
            label="记录连接"
            hint="记录 Xray 接受的每个连接(目标、入站、出口),显示在「连接」页;关闭可略微降低开销"
            checked={!f.no_access_log}
            onChange={(v) => set({ no_access_log: !v })}
          />
          {!client && <Toggle label="代理 UDP 流量" hint="游戏、语音等 UDP 应用也走代理" checked={f.proxy_udp} onChange={(v) => set({ proxy_udp: v })} />}
          <Toggle label="屏蔽 QUIC" hint="阻断 UDP 443,浏览器回落到 TCP,部分节点上更稳定" checked={f.block_quic} onChange={(v) => set({ block_quic: v })} />
          <Toggle label="屏蔽广告域名" hint="使用 geosite:category-ads-all" checked={f.block_ads} onChange={(v) => set({ block_ads: v })} />
        </Section>
        <Section id="speed" icon={Gauge} title="测速" desc="节点测速与节点组自动选择使用的地址。">
          <Field label="延迟测速地址" hint="真连接延迟测试与节点组自动选择使用,应返回 204 或小页面">
            <Input value={f.test_url} onChange={(e) => set({ test_url: e.target.value })} spellCheck={false} />
          </Field>
          <Field label="下载测速地址" hint="下载速度测试使用,应是足够大的文件(每个节点下载约 8 秒)" className="md:col-span-2">
            <Input value={f.speed_url} onChange={(e) => set({ speed_url: e.target.value })} spellCheck={false} />
          </Field>
        </Section>
        <Section id="advanced" icon={Wrench} title="高级" desc="端口、内核与数据目录。一般不需要修改。">
          {!client && (
            <Field label="TPROXY 端口">
              <Input type="number" value={f.tproxy_port} onChange={(e) => set({ tproxy_port: Number(e.target.value) })} />
            </Field>
          )}
          <Field label="Xray 日志级别">
            <Select
              value={f.log_level}
              onValueChange={(v) => set({ log_level: v })}
              options={[
                { value: 'warning', label: 'warning(默认)' },
                { value: 'info', label: 'info(含连接记录)' },
                { value: 'debug', label: 'debug' },
                { value: 'error', label: 'error' },
                { value: 'none', label: 'none' },
              ]}
            />
          </Field>
          <Field label="Xray 程序路径">
            <Input value={f.xray_bin} onChange={(e) => set({ xray_bin: e.target.value })} />
          </Field>
          <Field label="geodata 目录" hint="需包含 geoip.dat 与 geosite.dat">
            <Input value={f.asset_dir} onChange={(e) => set({ asset_dir: e.target.value })} />
          </Field>
          {!client && (
            <Field label="额外不拦截的网段" hint="每行一个 CIDR(IPv4 或 IPv6);私网/保留地址与本地 IPv6 前缀已内置" className="md:col-span-2">
              <Textarea rows={3} value={bypass} onChange={(e) => setBypass(e.target.value)} placeholder="203.0.113.0/24" />
            </Field>
          )}
        </Section>
        <Section
          id="notify"
          icon={BellRing}
          title="通知"
          desc="把服务重启、节点失效、节点组转移等事件推送到飞书或 Webhook。这里的修改立即生效,不需要「保存设置」和「应用」。"
        >
          <NotifySettings />
        </Section>
        <BackupSettings />
        {!client && <AccessSettings />}
        <AccountSettings />
      </div>
    </div>
  )
}

function BackupSettings() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const fileRef = useRef<HTMLInputElement>(null)
  const restore = useMutation({
    mutationFn: (data: unknown) => api<MutateResp>('/api/restore', { method: 'POST', body: data }),
    onSuccess: (r) => {
      notifySaved(r, '配置已恢复')
      qc.invalidateQueries()
    },
    onError,
  })
  const onFile = async (file: File) => {
    let data: unknown
    try {
      data = JSON.parse(await file.text())
    } catch {
      toast.error('文件不是有效的 JSON')
      return
    }
    if (await ask({ title: '恢复配置', body: '将用备份替换当前的节点、订阅、规则、节点组、设备与设置(管理员账号不变)。', danger: true, confirmLabel: '恢复' }))
      restore.mutate(data)
  }
  return (
    <Section id="backup" icon={Archive} title="备份与恢复" desc="备份包含节点凭据与订阅地址(含令牌),请妥善保管;不包含管理员账号。">
      <div className="flex flex-wrap gap-2 md:col-span-2">
        <Button size="sm" asChild>
          <a href="/api/backup" download>
            <FileDown className="size-4" /> 下载备份
          </a>
        </Button>
        <Button size="sm" loading={restore.isPending} onClick={() => fileRef.current?.click()}>
          <FileUp className="size-4" /> 从文件恢复
        </Button>
        <input
          ref={fileRef}
          type="file"
          accept="application/json,.json"
          className="hidden"
          onChange={(e) => {
            const f = e.target.files?.[0]
            e.target.value = ''
            if (f) void onFile(f)
          }}
        />
      </div>
      {confirmNode}
    </Section>
  )
}

interface WebPorts {
  supported: boolean
  tls: boolean
  port: number
  http_port: number
  redirecting: boolean
  redirect_error?: string
}

/** 管理界面端口:独立接口,保存后立即生效,不经过「应用」 */
function AccessSettings() {
  const q = useQuery({ queryKey: ['web-ports'], queryFn: () => api<WebPorts>('/api/web') })
  const [port, setPort] = useState('')
  const [httpPort, setHttpPort] = useState('')
  const { confirm: ask, confirmNode } = useConfirm()
  useEffect(() => {
    if (!q.data) return
    setPort(String(q.data.port))
    setHttpPort(String(q.data.http_port))
  }, [q.data])
  const save = useMutation({
    mutationFn: () => api<WebPorts>('/api/web', { method: 'PUT', body: { port: Number(port), http_port: Number(httpPort) } }),
    onSuccess: (data) => {
      toast.success('访问端口已更新')
      const moved = data.port !== q.data?.port
      // 端口变了,当前页面的地址随之失效:跳到新地址(登录状态保留)
      if (moved) setTimeout(() => window.location.assign(`${location.protocol}//${location.hostname}:${data.port}/settings`), 800)
      else void q.refetch()
    },
    onError,
  })
  const d = q.data
  if (!d?.supported) return null
  const valid = (v: string, min: number) => /^\d+$/.test(v) && Number(v) >= min && Number(v) <= 65535
  const same = port === httpPort
  async function submit() {
    if (
      Number(port) !== d!.port &&
      !(await ask({
        title: '修改访问端口?',
        body: `之后要用 ${location.protocol}//${location.hostname}:${port} 访问管理界面。请确认该端口没有被防火墙拦截。`,
        confirmLabel: '修改',
      }))
    )
      return
    save.mutate()
  }
  return (
    <Section id="access" icon={Globe} title="访问端口" desc="管理界面的端口,保存后立即生效。">
      {confirmNode}
      <Field label={d.tls ? 'HTTPS 端口' : '端口'} hint="默认 443">
        <Input inputMode="numeric" value={port} onChange={(e) => setPort(e.target.value.trim())} />
      </Field>
      {d.tls && (
        <Field
          label="HTTP 跳转端口"
          hint={d.redirect_error ? undefined : '访问此端口自动跳到 HTTPS;填 0 关闭'}
          error={same ? '不能与 HTTPS 端口相同' : d.redirect_error ? `当前未跳转:${d.redirect_error}` : undefined}
        >
          <Input inputMode="numeric" value={httpPort} onChange={(e) => setHttpPort(e.target.value.trim())} />
        </Field>
      )}
      <p className="text-xs text-muted md:col-span-2">若运行在 Docker 中:仅 host 网络下这里的修改直接有效,其他网络模式还需要同步修改 Docker 的端口映射。</p>
      <div className="flex justify-end md:col-span-2">
        <Button variant="primary" loading={save.isPending} disabled={!valid(port, 1) || !valid(httpPort, 0) || same} onClick={() => void submit()}>
          保存端口
        </Button>
      </div>
    </Section>
  )
}

function AccountSettings() {
  const qc = useQueryClient()
  const me = useQuery({ queryKey: ['me'], queryFn: () => api<{ username: string }>('/api/auth/me') })
  const [username, setUsername] = useState('')
  const [cur, setCur] = useState('')
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  useEffect(() => {
    if (me.data) setUsername(me.data.username)
  }, [me.data])
  const save = useMutation({
    mutationFn: () => api('/api/auth/account', { method: 'PUT', body: { current_password: cur, username, new_password: pw } }),
    onSuccess: () => {
      toast.success('账号已更新,请重新登录')
      qc.invalidateQueries({ queryKey: ['me'] })
    },
    onError,
  })
  const mismatch = pw2 !== '' && pw !== pw2
  return (
    <Section id="account" icon={UserRound} title="管理员账号" desc="密码至少 10 位,包含大小写字母、数字、符号中的三类。修改后所有会话需要重新登录。">
      <Field label="用户名">
        <Input value={username} autoComplete="username" onChange={(e) => setUsername(e.target.value)} />
      </Field>
      <Field label="当前密码">
        <Input type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} />
      </Field>
      <Field label="新密码">
        <Input type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} />
      </Field>
      <Field label="确认新密码" error={mismatch ? '两次输入不一致' : undefined}>
        <Input type="password" autoComplete="new-password" value={pw2} onChange={(e) => setPw2(e.target.value)} />
      </Field>
      <div className="flex justify-end md:col-span-2">
        <Button variant="primary" loading={save.isPending} disabled={!cur || !pw || mismatch} onClick={() => save.mutate()}>
          更新账号
        </Button>
      </div>
    </Section>
  )
}

export default function SettingsPage() {
  return (
    <div className="mx-auto w-full max-w-6xl p-4 md:p-6">
      <ProxySettings />
    </div>
  )
}
