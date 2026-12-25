export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

/** 所有请求都带自定义头 X-StarGate(服务端据此做 CSRF 防护)。 */
export async function api<T = unknown>(path: string, opts: { method?: string; body?: unknown } = {}): Promise<T> {
  const res = await fetch(path, {
    method: opts.method ?? (opts.body !== undefined ? 'POST' : 'GET'),
    credentials: 'same-origin',
    headers: { 'X-StarGate': '1', ...(opts.body !== undefined ? { 'Content-Type': 'application/json' } : {}) },
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
  })
  let data: unknown = null
  try {
    data = await res.json()
  } catch {
    /* 空响应 */
  }
  if (!res.ok) {
    const msg = (data as { error?: string } | null)?.error ?? `请求失败 (${res.status})`
    if (res.status === 401 && !path.startsWith('/api/auth/login')) window.dispatchEvent(new Event('stargate:unauthorized'))
    throw new ApiError(res.status, msg)
  }
  return data as T
}

export interface NodeItem {
  id: string
  name: string
  protocol: string
  address: string
  port: number
  transport: string
  security: string
  subscription_id?: string
  stale?: boolean
  tests: Partial<Record<TestKind, TestResult>>
  active: boolean
  needs_pin?: boolean
}
export type TestKind = 'tcp' | 'icmp' | 'real' | 'udp' | 'speed'
export interface TestResult {
  value?: number
  error?: string
  at?: number
}
export const TEST_KINDS: { kind: TestKind; label: string; short: string; hint: string }[] = [
  { kind: 'real', label: '真连接延迟', short: 'URL', hint: '经节点实际请求测速地址(含握手),最能反映可用性' },
  { kind: 'tcp', label: 'TCP 延迟', short: 'TCP', hint: '只测到服务器端口的 TCP 连接时间,不代表节点可用' },
  { kind: 'icmp', label: 'ICMP Ping', short: 'Ping', hint: '对服务器地址发 ICMP 回显,部分服务器会屏蔽 Ping' },
  { kind: 'udp', label: 'UDP 延迟', short: 'UDP', hint: '经节点向 8.8.8.8 发送 DNS 查询,检查 UDP 转发(游戏/语音)' },
  { kind: 'speed', label: '下载速度', short: '速度', hint: '经节点下载测速文件约 8 秒,逐个测试,耗时较长' },
]
export interface Job {
  key: string
  label: string
  running: boolean
  done: number
  total: number
  bytes?: number
  size?: number
  stage?: string
  message?: string
  error?: string
  started: number
  finished?: number
}
export interface ChangesData {
  running: boolean
  pending: boolean
  sections: string[]
}

/** 节点编辑表单(含凭据,仅管理员可见) */
export interface NodeForm {
  id?: string
  name: string
  protocol: string
  address: string
  port: number
  params: Record<string, string>
  subscription_id?: string
}
export interface SubItem {
  id: string
  name: string
  host: string
  url: string
  user_agent: string
  updated: string
  last_error: string
  node_count: number
  exclude: string
  via_proxy: boolean
  upload: number
  download: number
  total: number
  expire: number
}
export interface FailoverCheck {
  url?: string
  interval?: number
  timeout?: number
  fails?: number
  no_failback?: boolean
  cooldown?: number
}
export interface FOMember {
  node_id: string
  name: string
  known: boolean
  ok: boolean
  ms?: number
  error?: string
  at?: number
}
export interface FOState {
  group_id: string
  name: string
  current: string
  fails: number
  since: number
  down: boolean
  check: FailoverCheck
  members: FOMember[]
}
export interface FOEvent {
  t: number
  group_id: string
  group: string
  from: string
  to: string
  reason: string
}
export interface GroupItem {
  id: string
  name: string
  nodes?: string[]
  filter?: string
  strategy: 'leastPing' | 'failover' | 'random' | 'roundRobin'
  check?: FailoverCheck
  members: NodeItem[]
  active: boolean
  selected?: string
  error?: string
  failover?: FOState
}
export interface RuleItem {
  id?: string
  name: string
  enabled: boolean
  domains?: string[]
  ips?: string[]
  ports?: string
  network?: '' | 'tcp' | 'udp'
  protocol?: string[]
  sources?: string[]
  process?: string[]
  target: string
}
export interface InboundItem {
  id?: string
  name: string
  enabled: boolean
  protocol: 'mixed' | 'socks' | 'http'
  listen: string
  listens?: string[]
  port: number
  user?: string
  pass?: string
  target?: string
  split?: boolean
}
export interface Schedule {
  enabled: boolean
  kind: 'interval' | 'daily' | 'weekly'
  hours?: number
  at?: string
  weekday?: number
}
export interface ScheduleView {
  name: 'subs' | 'geo' | 'xray'
  label: string
  schedule: Schedule
  state?: { last_run?: number; ok: boolean; message?: string }
  next?: number
  running: boolean
}
export type DeviceMode = 'proxy' | 'direct' | 'global' | 'block'
export interface DeviceItem {
  id?: string
  name: string
  addr: string
  mode: DeviceMode
  enabled: boolean
}
export type ProxyMode = 'rule' | 'gfwlist' | 'global' | 'direct'
export interface StatusData {
  version: string
  enabled: boolean
  node_count: number
  sub_count: number
  group_count: number
  rule_count: number
  device_count: number
  tproxy_port: number
  proxy_mode: ProxyMode
  dns_hijack: boolean
  inbound_ports: number[]
  default_device_mode: 'proxy' | 'direct'
  active_node?: NodeItem
  active_group?: { id: string; name: string; strategy: string; current?: string; current_id?: string }
  run_mode: RunMode
  tun: boolean
  system_proxy_mode: SysProxyMode
  /** 系统代理实际指向的入站(第一个启用的 SOCKS5+HTTP / HTTP 入站);没有则为空 */
  sys_proxy_inbound?: { id: string; name: string; addr: string }
  service: {
    running: boolean
    rules_loaded: boolean
    xray_listening: boolean
    started_at?: string
    last_error?: string
    warnings?: string[]
    run_mode: RunMode
    system_proxy?: 'on' | 'off' | 'other' | 'unsupported'
    proxy_addr?: string
    elevated: boolean
    tun: boolean
  }
}
export interface Conn {
  id: number
  t: number
  src: string
  net: 'tcp' | 'udp'
  host: string
  port: number
  in: string
  out: string
  kind: 'node' | 'direct' | 'block' | 'dns' | 'other'
  rule: boolean
  proc?: string
  self: boolean
}
export interface ConnData {
  enabled: boolean
  running: boolean
  items: Conn[]
  last: number
}
export type RunMode = 'gateway' | 'client'
export type SysProxyMode = 'set' | 'clear' | 'keep'
export const SYS_PROXY_MODES: { value: SysProxyMode; label: string; hint: string }[] = [
  { value: 'set', label: '自动设置', hint: '代理运行时把 Windows 系统代理指向下方「代理入站」里的本机代理端口,停止时恢复' },
  { value: 'clear', label: '清除', hint: '关闭系统代理(应用需自行配置代理)' },
  { value: 'keep', label: '不改变', hint: '不修改系统代理设置' },
]
export interface DoctorCheck {
  name: string
  status: 'ok' | 'warn' | 'fail'
  detail: string
}
export interface SettingsData {
  proxy_mode: ProxyMode
  dns: string
  remote_dns: string
  dns_hijack: boolean
  tproxy_port: number
  block_ads: boolean
  block_quic: boolean
  proxy_udp: boolean
  xray_bin: string
  asset_dir: string
  extra_bypass: string[]
  test_url: string
  speed_url: string
  ipv6_mode: 'ipv4' | 'tproxy' | 'off'
  ipv6_ra: boolean
  interface: string
  detected_interface?: string
  lan_prefixes6?: string[]
  log_level: string
  geo_base: string
  xray_base: string
  run_mode: RunMode
  client_only: boolean
  system_proxy: SysProxyMode
  system_proxy_supported: boolean
  sys_proxy_bypass: string
  sys_proxy_loopback: boolean
  sys_proxy_lan: boolean
  sys_proxy_loopback_list: string
  sys_proxy_lan_list: string
  sys_proxy_inbound: string
  always_admin: boolean
  tun: boolean
  tun_ipv6: boolean
  tun_strict: boolean
  no_access_log: boolean
  elevated: boolean
}
export interface StatItem {
  tag: string
  name: string
  sub?: string
  kind: 'node' | 'direct' | 'block' | 'dns' | 'inbound'
  up: number
  down: number
}
export interface StatsData {
  running: boolean
  time: number
  proxy: { up: number; down: number }
  direct: { up: number; down: number }
  outbounds: StatItem[]
  inbounds: StatItem[]
}
export interface CheckItem {
  id: string
  name: string
  group: string
  via: 'proxy' | 'direct'
  method: string
}
export interface CheckResult {
  id: string
  ms?: number
  error?: string
  detail?: string
}
export interface Category {
  code: string
  count: number
}
export interface GeoDetail {
  name: string
  size: number
  modified?: string
  missing?: boolean
  sha256?: string
  version?: string
  source?: string
  categories: number
  key: Category[]
  error?: string
}
export interface CoreData {
  xray: { path: string; version: string; managed: boolean }
  geo: GeoDetail[]
  jobs: Record<string, Job>
  running: boolean
  stargate_version: string
  geo_base: string
  xray_base: string
  asset_dir: string
}
export interface RemoteInfo {
  version?: string
  sha256?: string
  update: boolean
  note?: string
}
/** 修改类接口的通用返回:配置是否重载、重载错误 */
export interface MutateResp {
  restarted?: boolean
  applied?: boolean
  pending?: boolean
  held?: boolean // 已保存,但因为还有其他待应用的更改,没有自动应用
  reload_error?: string
}

export const MODE_LABEL: Record<ProxyMode, string> = {
  rule: '绕过大陆',
  gfwlist: 'GFW 列表',
  global: '全局代理',
  direct: '全部直连',
}
export const MODE_HINT: Record<ProxyMode, string> = {
  rule: '国内网站与 IP 直连,其余走代理(推荐)',
  gfwlist: '仅 GFW 列表中的网站走代理,其余直连',
  global: '除局域网外全部走代理',
  direct: '全部直连,仅自定义规则生效',
}

export function formatBytes(n: number): string {
  if (!n || n < 0) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return `${n >= 100 || i === 0 ? n.toFixed(0) : n.toFixed(1)} ${u[i]}`
}

export function formatSpeed(bps: number): string {
  return `${formatBytes(bps)}/s`
}

export function latencyTone(ms: number): 'success' | 'warning' | 'danger' | 'neutral' {
  if (ms === 0) return 'neutral'
  if (ms < 0) return 'danger'
  if (ms < 300) return 'success'
  if (ms < 800) return 'warning'
  return 'danger'
}

/** 单项测试结果的显示文字与色调 */
export function testView(kind: TestKind, r?: TestResult): { text: string; tone: 'success' | 'warning' | 'danger' | 'neutral' } {
  if (!r) return { text: '-', tone: 'neutral' }
  if (r.error) return { text: r.error, tone: 'danger' }
  const v = r.value ?? 0
  if (kind === 'speed') {
    const mb = v / 1024 / 1024
    return { text: formatSpeed(v), tone: mb >= 5 ? 'success' : mb >= 1 ? 'warning' : 'danger' }
  }
  return { text: `${v} ms`, tone: latencyTone(v) }
}

/** 排序用:失败排在未测之后 */
export function testSortKey(kind: TestKind, r?: TestResult): number {
  if (!r) return 1e12
  if (r.error) return 1e13
  return kind === 'speed' ? -(r.value ?? 0) : (r.value ?? 0)
}

/** 修改成功后的统一提示 */
export function reloadNote(r: MutateResp | undefined, ok: string): { ok: boolean; msg: string } {
  if (r?.reload_error) return { ok: false, msg: `已保存,但应用失败: ${r.reload_error}` }
  if (r?.held) return { ok: true, msg: `${ok}。还有其他未应用的更改,请在顶部确认后一起应用` }
  if (r?.pending) return { ok: true, msg: `${ok},点击顶部「应用」后生效` }
  return { ok: true, msg: r?.restarted ? `${ok},已应用` : ok }
}

export interface TrafficItem {
  tag: string
  name: string
  sub?: string
  kind: 'node' | 'direct'
  up: number
  down: number
}
export interface TrafficDay {
  date: string
  proxy_up: number
  proxy_down: number
  direct_up: number
  direct_down: number
}
export interface TrafficData {
  days: number
  items: TrafficItem[]
  daily: TrafficDay[]
  reset: string
}

export type NotifyLevel = 'info' | 'warn' | 'error'
export interface NotifyChannel {
  id: string
  name: string
  type: 'feishu' | 'webhook'
  url: string
  secret?: string
  enabled: boolean
  min_level?: NotifyLevel
  via_proxy?: boolean
}
export interface NotifyConfig {
  enabled: boolean
  channels: NotifyChannel[]
  events?: Record<string, { enabled: boolean; level?: NotifyLevel }>
  throttle?: number
  max_age?: number
}
export interface NotifyDef {
  type: string
  name: string
  desc: string
  group: string
  level: NotifyLevel
  default: boolean
  throttle?: number
}
export interface NotifyQueueItem {
  id: string
  channel: string
  channel_name: string
  event: { type: string; title?: string; message: string; time: string }
  level: NotifyLevel
  tries: number
  next: string
  last_error?: string
}
export interface NotifyRecord {
  time: string
  channel: string
  type: string
  level: NotifyLevel
  title: string
  result: 'sent' | 'failed' | 'dropped'
  error?: string
  tries?: number
  delayed?: boolean
}
export interface NotifyStatus {
  queue: NotifyQueueItem[]
  history: NotifyRecord[]
}
export interface NotifyData {
  config: NotifyConfig
  catalog: NotifyDef[]
  status: NotifyStatus
}

export interface UpdateState {
  current: string
  supported: boolean
  reason?: string
  latest?: string
  notes?: string
  url?: string
  has_update: boolean
  job?: Job
  last?: { version: string; ok: boolean; error?: string; time: number }
}
