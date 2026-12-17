import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FileDown, FileUp } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Badge } from '../shared/ui/badge'
import { Button } from '../shared/ui/button'
import { Card } from '../shared/ui/card'
import { useConfirm } from '../shared/ui/confirm'
import { Input, Textarea } from '../shared/ui/input'
import { Field } from '../shared/ui/label'
import { Select } from '../shared/ui/select'
import { Switch } from '../shared/ui/switch'
import { TopBar } from '../shared/TopBar'
import { api, SYS_PROXY_MODES, type InboundItem, type MutateResp, type SettingsData } from '../lib/api'
import { notifySaved, onError } from '../lib/notify'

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
    <label className="flex items-center justify-between gap-3 rounded-xl border border-border px-3 py-2 text-sm">
      <span>
        {label}
        {hint && <span className="block text-xs text-muted">{hint}</span>}
      </span>
      <Switch checked={checked} disabled={disabled} onCheckedChange={onChange} />
    </label>
  )
}

function Section({ title, desc, children }: { title: string; desc?: string; children: ReactNode }) {
  return (
    <div className="grid gap-4">
      <div>
        <h3 className="text-sm font-semibold">{title}</h3>
        {desc && <p className="mt-0.5 text-xs text-muted">{desc}</p>}
      </div>
      <div className="grid gap-4 md:grid-cols-2">{children}</div>
    </div>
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
  return (
    <Card className="grid gap-6 p-5">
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
        {client && (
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
        )}
        {client && (
          <Field label="系统代理入口(立即生效)" hint="系统代理(以及用环境变量的程序)接入的本机代理端口;被选中的入站不能在「代理入站」里删除或停用">
            <Select
              value={f.sys_proxy_inbound}
              onValueChange={(v) => sysProxy.mutate({ mode: f.system_proxy, inbound: v })}
              options={(inbounds.data ?? [])
                .filter((x) => x.enabled && x.protocol !== 'socks')
                .map((x) => ({ value: x.id ?? '', label: x.name, hint: `${x.listen}:${x.port}` }))}
            />
          </Field>
        )}
        {client && f.system_proxy_supported && (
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
      <Section title="DNS" desc="国内域名用国内 DNS 解析;需要代理的域名经代理用远程 DNS 解析,避免 DNS 污染。">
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
          title="TUN 模式"
          desc="用虚拟网卡接管本机所有程序的流量(包括不支持代理设置的程序),由 Xray 原生实现。需要管理员权限,Windows 还需要 wintun.dll(安装 Xray 时已一并安装)。"
        >
          {f.client_only && (
            <Toggle
              label="总是以管理员身份运行"
              hint={
                (f.elevated ? '当前已是管理员。' : '当前不是管理员,保存后重启 PGM 会弹出一次 UAC 确认。') +
                '开启后每次启动自动提权,开机自启改用「最高权限」计划任务(登录时不再弹 UAC),切换 TUN 不会再因权限失败'
              }
              checked={f.always_admin}
              onChange={(v) => set({ always_admin: v })}
            />
          )}
          <Toggle
            label="启用 TUN 模式(立即生效)"
            hint={f.elevated ? '已具备管理员权限' : '当前没有管理员权限,无法开启:请先在仪表盘点「以管理员身份重新启动」(或开启下面的「总是以管理员身份运行」)'}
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
      <Section title="代理行为">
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
      <Section title="测速">
        <Field label="延迟测速地址" hint="真连接延迟测试与节点组自动选择使用,应返回 204 或小页面">
          <Input value={f.test_url} onChange={(e) => set({ test_url: e.target.value })} spellCheck={false} />
        </Field>
        <Field label="下载测速地址" hint="下载速度测试使用,应是足够大的文件(每个节点下载约 8 秒)" className="md:col-span-2">
          <Input value={f.speed_url} onChange={(e) => set({ speed_url: e.target.value })} spellCheck={false} />
        </Field>
      </Section>
      <Section title="高级">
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
    </Card>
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
    <Card className="grid gap-3 p-5">
      <div>
        <h2 className="font-semibold">备份与恢复</h2>
        <p className="mt-1 text-xs text-muted">备份包含节点凭据与订阅地址(含令牌),请妥善保管;不包含管理员账号。</p>
      </div>
      <div className="flex flex-wrap gap-2">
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
    </Card>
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
    <Card className="p-5">
      <h2 className="mb-1 font-semibold">管理员账号</h2>
      <p className="mb-4 text-xs text-muted">密码至少 10 位,包含大小写字母、数字、符号中的三类。修改后所有会话需要重新登录。</p>
      <div className="grid gap-4 md:grid-cols-2">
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
      </div>
      <div className="mt-4 flex justify-end">
        <Button variant="primary" loading={save.isPending} disabled={!cur || !pw || mismatch} onClick={() => save.mutate()}>
          更新账号
        </Button>
      </div>
    </Card>
  )
}

export default function SettingsPage() {
  return (
    <div className="mx-auto grid w-full max-w-4xl gap-4 p-4 md:p-6">
      <ProxySettings />
      <BackupSettings />
      <AccountSettings />
    </div>
  )
}
