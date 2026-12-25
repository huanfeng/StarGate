import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, CircleAlert, DownloadCloud, ListTree, RefreshCw, SearchCheck } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Badge, Button, Card, Dialog, Input, Field, Select, TopBar } from '@star/ui'
import { api, formatBytes, type Category, type CoreData, type GeoDetail, type UpdateState, type Job, type RemoteInfo, type SettingsData } from '../lib/api'
import { onError } from '../lib/notify'
import { ScheduleCard } from '../components/ScheduleCard'

const GEO_SOURCES = [
  {
    value: 'https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download',
    label: 'Loyalsoldier(推荐)',
    hint: '含 gfw / greatfire / cn / 广告等分类,每日更新',
  },
  { value: 'https://github.com/MetaCubeX/meta-rules-dat/releases/latest/download', label: 'MetaCubeX', hint: '分类更细,含 gfw / cn / 各类服务' },
]
const XRAY_SOURCES = [{ value: 'https://github.com/XTLS/Xray-core/releases/latest/download', label: 'GitHub 官方发布', hint: 'XTLS/Xray-core' }]

const GEO_DESC: Record<string, string> = {
  'geoip.dat': 'IP 库:国内 IP(cn)、局域网(private)等,用于「绕过大陆」等模式按 IP 分流',
  'geosite.dat': '域名库:GFWList(gfw)、国内域名(cn)、广告(category-ads-all)等,用于按域名分流',
}

/** 组件任务的进度显示 */
function JobProgress({ job }: { job: Job }) {
  const pct = job.size && job.size > 0 ? Math.min(100, ((job.bytes ?? 0) / job.size) * 100) : null
  return (
    <div className="grid gap-1.5">
      <div className="flex items-center justify-between gap-2 text-xs text-muted">
        <span>{job.stage || '准备中'}…</span>
        {job.bytes ? (
          <span className="tabular-nums">
            {formatBytes(job.bytes)}
            {job.size && job.size > 0 ? ` / ${formatBytes(job.size)}` : ''}
          </span>
        ) : null}
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-surface-2">
        {pct !== null ? (
          <div className="h-full bg-accent transition-[width]" style={{ width: `${pct}%` }} />
        ) : (
          <div className="h-full w-1/3 animate-pulse rounded-full bg-accent/60" />
        )}
      </div>
    </div>
  )
}

function ComponentCard({
  title,
  desc,
  status,
  info,
  component,
  job,
  canUpdate,
  extra,
}: {
  title: string
  desc: string
  status: ReactNode
  info: ReactNode
  component: string
  job?: Job
  canUpdate: boolean
  extra?: ReactNode
}) {
  const qc = useQueryClient()
  const [remote, setRemote] = useState<{ r: RemoteInfo; via: string } | null>(null)
  const check = useMutation({
    mutationFn: () => api<{ remote: RemoteInfo; via: string }>('/api/core/check', { method: 'POST', body: { component } }),
    onSuccess: (r) => setRemote({ r: r.remote, via: r.via }),
    onError,
  })
  const update = useMutation({
    mutationFn: () => api<Job>('/api/core/update', { method: 'POST', body: { component } }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['core'] }),
    onError,
  })
  // 任务结束时提示一次
  const prev = useRef<boolean | undefined>(undefined)
  useEffect(() => {
    if (prev.current && job && !job.running) {
      if (job.error) toast.error(`${job.label}失败: ${job.error}`)
      else toast.success(`${job.label}: ${job.message ?? '完成'}`)
      setRemote(null)
    }
    prev.current = job?.running
  }, [job])
  const running = !!job?.running || update.isPending
  return (
    <Card className="grid gap-3 p-5">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2 font-semibold">{title}</div>
          <p className="mt-0.5 text-xs text-muted">{desc}</p>
        </div>
        <span className="shrink-0">{status}</span>
      </div>
      <div className="grid gap-1 text-xs text-muted">{info}</div>
      {job?.running ? (
        <JobProgress job={job} />
      ) : (
        job?.error && (
          <div className="flex items-start gap-2 rounded-xl bg-danger-soft px-3 py-2 text-xs text-danger">
            <CircleAlert className="mt-0.5 size-3.5 shrink-0" />
            <span className="break-all">上次更新失败:{job.error}</span>
          </div>
        )
      )}
      {remote && !running && (
        <div className="flex flex-wrap items-center gap-2 rounded-xl border border-border px-3 py-2 text-xs">
          {remote.r.update ? <DownloadCloud className="size-4 text-accent" /> : <CheckCircle2 className="size-4 text-success" />}
          <span>
            {remote.r.update ? '有可用更新' : '已是最新'}
            {remote.r.version && <span className="text-muted">,远程版本 {remote.r.version}</span>}
            {remote.r.note && <span className="text-muted">({remote.r.note})</span>}
            <span className="text-muted">,{remote.via}检查</span>
          </span>
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        <Button size="sm" loading={check.isPending} disabled={running} onClick={() => check.mutate()}>
          <SearchCheck className="size-4" /> 检查更新
        </Button>
        <Button
          size="sm"
          variant={remote?.r.update ? 'primary' : 'soft'}
          loading={running}
          disabled={!canUpdate}
          tooltip={canUpdate ? '下载、校验并用当前配置验证通过后替换' : 'Xray 不是由 StarGate 安装的,请手动更新'}
          onClick={() => update.mutate()}
        >
          <RefreshCw className="size-4" /> {running ? '更新中' : '更新'}
        </Button>
        {extra}
      </div>
    </Card>
  )
}

function CategoriesDialog({ file, open, onOpenChange }: { file: string; open: boolean; onOpenChange: (v: boolean) => void }) {
  const [q, setQ] = useState('')
  const cats = useQuery({
    queryKey: ['geo-cats', file],
    queryFn: () => api<Category[]>(`/api/core/categories?file=${encodeURIComponent(file)}`),
    enabled: open,
  })
  const list = (cats.data ?? []).filter((c) => !q || c.code.includes(q.toLowerCase()))
  const prefix = file === 'geoip.dat' ? 'geoip:' : 'geosite:'
  return (
    <Dialog open={open} onOpenChange={onOpenChange} title={`${file} 分类`} description={`在分流规则中以「${prefix}分类名」引用。`}>
      <div className="grid gap-3">
        <Input placeholder="搜索分类" aria-label="搜索分类" value={q} onChange={(e) => setQ(e.target.value)} />
        <div className="max-h-[50vh] overflow-y-auto rounded-xl border border-border">
          {cats.isLoading && <p className="p-3 text-sm text-muted">读取中…</p>}
          {list.map((c) => (
            <div key={c.code} className="flex items-center justify-between gap-2 border-b border-border px-3 py-1.5 text-sm last:border-0">
              <code className="truncate">
                {prefix}
                {c.code}
              </code>
              <span className="shrink-0 text-xs tabular-nums text-muted">{c.count.toLocaleString()} 条</span>
            </div>
          ))}
          {cats.data && list.length === 0 && <p className="p-3 text-sm text-muted">没有匹配的分类</p>}
        </div>
        {cats.data && <p className="text-xs text-muted">共 {cats.data.length} 个分类</p>}
      </div>
    </Dialog>
  )
}

function GeoCard({ g, job }: { g: GeoDetail; job?: Job }) {
  const [cats, setCats] = useState(false)
  return (
    <>
      <ComponentCard
        title={g.name}
        desc={GEO_DESC[g.name] ?? ''}
        component={g.name}
        job={job}
        canUpdate
        status={
          g.missing ? <Badge tone="danger">缺失</Badge> : g.error ? <Badge tone="danger">异常</Badge> : <Badge tone="success">{g.version || '正常'}</Badge>
        }
        info={
          g.missing ? (
            <span>文件不存在,请点击「更新」下载。</span>
          ) : (
            <>
              <span>
                {formatBytes(g.size)} · {g.categories} 个分类 · 更新于 {g.modified ? new Date(g.modified).toLocaleString() : '-'}
              </span>
              {g.sha256 && <span className="break-all font-mono text-[11px]">SHA-256 {g.sha256.slice(0, 16)}…</span>}
              {g.error && <span className="text-danger">{g.error}</span>}
              {g.key.length > 0 && (
                <div className="mt-1 flex flex-wrap gap-1.5">
                  {g.key.map((c) => (
                    <Badge key={c.code} className="tabular-nums">
                      {c.code} · {c.count.toLocaleString()}
                    </Badge>
                  ))}
                </div>
              )}
            </>
          )
        }
        extra={
          !g.missing && (
            <Button size="sm" variant="ghost" onClick={() => setCats(true)}>
              <ListTree className="size-4" /> 查看分类
            </Button>
          )
        }
      />
      <CategoriesDialog file={g.name} open={cats} onOpenChange={setCats} />
    </>
  )
}

function AppUpdateCard() {
  const qc = useQueryClient()
  // 安装时服务会重启,期间请求失败属正常,继续轮询直到版本变化
  const [waiting, setWaiting] = useState<string | null>(null)
  const q = useQuery({
    queryKey: ['update'],
    queryFn: () => api<UpdateState>('/api/update'),
    refetchInterval: (x) => (x.state.data?.job?.running || waiting ? 1500 : false),
  })
  const u = q.data
  const check = useMutation({
    mutationFn: () => api<UpdateState>('/api/update/check', { method: 'POST', body: {} }),
    onSuccess: (r) => qc.setQueryData(['update'], r),
    onError,
  })
  const apply = useMutation({
    mutationFn: () => api<Job>('/api/update/apply', { method: 'POST', body: {} }),
    onSuccess: () => {
      setWaiting(u?.current ?? null)
      return qc.invalidateQueries({ queryKey: ['update'] })
    },
    onError,
  })
  useEffect(() => {
    if (!waiting || !u) return
    if (u.current !== waiting) {
      toast.success(`StarGate 已更新到 ${u.current},页面即将刷新`)
      setWaiting(null)
      setTimeout(() => location.reload(), 1500)
    } else if (u.job?.error || (u.last && !u.last.ok)) {
      toast.error(`更新失败: ${u.job?.error ?? u.last?.error}`)
      setWaiting(null)
    }
  }, [u, waiting])
  if (!u) return null
  const running = !!u.job?.running || !!waiting || apply.isPending
  return (
    <Card className="grid gap-3 p-5">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="font-semibold">StarGate</div>
          <p className="mt-0.5 text-xs text-muted">本程序。仅在你点击时检查和更新;更新会重启 StarGate,代理短暂中断。</p>
        </div>
        <Badge tone="success">v{u.current}</Badge>
      </div>
      {!u.supported && <p className="text-xs text-muted">{u.reason}</p>}
      {u.latest && (
        <div className="grid gap-1 rounded-xl border border-border px-3 py-2 text-xs">
          <span>{u.has_update ? `有新版本 ${u.latest}` : '已是最新版本'}</span>
          {u.has_update && u.notes && <pre className="max-h-40 overflow-auto whitespace-pre-wrap text-muted">{u.notes}</pre>}
          {u.url && (
            <a className="text-accent" href={u.url} target="_blank" rel="noreferrer">
              发布说明
            </a>
          )}
        </div>
      )}
      {u.job?.running && <JobProgress job={u.job} />}
      {!running && (u.job?.error || (u.last && !u.last.ok)) && (
        <div className="flex items-start gap-2 rounded-xl bg-danger-soft px-3 py-2 text-xs text-danger">
          <CircleAlert className="mt-0.5 size-3.5 shrink-0" />
          <span className="break-all">上次更新失败:{u.job?.error ?? u.last?.error}</span>
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        <Button size="sm" loading={check.isPending} disabled={running} onClick={() => check.mutate()}>
          <SearchCheck className="size-4" /> 检查更新
        </Button>
        {u.supported && u.has_update && (
          <Button size="sm" variant="primary" loading={running} onClick={() => apply.mutate()}>
            <RefreshCw className="size-4" /> {running ? '更新中' : `更新到 ${u.latest}`}
          </Button>
        )}
      </div>
    </Card>
  )
}

function SourceSettings({ core }: { core: CoreData }) {
  const qc = useQueryClient()
  const [geo, setGeo] = useState(core.geo_base)
  const [xr, setXr] = useState(core.xray_base)
  useEffect(() => {
    setGeo(core.geo_base)
    setXr(core.xray_base)
  }, [core.geo_base, core.xray_base])
  const save = useMutation({
    mutationFn: async () => {
      const cur = await api<SettingsData>('/api/settings')
      return api('/api/settings', { method: 'PUT', body: { ...cur, geo_base: geo.trim(), xray_base: xr.trim() } })
    },
    onSuccess: () => toast.success('下载源已保存'),
    onError,
    onSettled: () => qc.invalidateQueries({ queryKey: ['core'] }),
  })
  const preset = (list: { value: string }[], v: string) => (list.some((x) => x.value === v) ? v : 'custom')
  const dirty = geo.trim() !== core.geo_base || xr.trim() !== core.xray_base
  return (
    <Card className="grid gap-4 p-5">
      <div>
        <h2 className="font-semibold">下载源</h2>
        <p className="mt-0.5 text-xs text-muted">GitHub 不可直连时,可在透明代理运行后更新(自动经代理下载),或填写镜像地址。</p>
      </div>
      <div className="grid gap-4 md:grid-cols-2">
        <Field label="规则数据(geoip / geosite)">
          <Select
            value={preset(GEO_SOURCES, geo)}
            onValueChange={(v) => v !== 'custom' && setGeo(v)}
            options={[...GEO_SOURCES, { value: 'custom', label: '自定义 / 镜像', hint: '在下方填写目录前缀' }]}
          />
          <Input className="mt-2" value={geo} onChange={(e) => setGeo(e.target.value)} spellCheck={false} aria-label="规则数据下载地址" />
        </Field>
        <Field label="Xray 内核">
          <Select
            value={preset(XRAY_SOURCES, xr)}
            onValueChange={(v) => v !== 'custom' && setXr(v)}
            options={[...XRAY_SOURCES, { value: 'custom', label: '自定义 / 镜像', hint: '在下方填写 Release 目录前缀' }]}
          />
          <Input className="mt-2" value={xr} onChange={(e) => setXr(e.target.value)} spellCheck={false} aria-label="Xray 下载地址" />
        </Field>
      </div>
      <div className="flex justify-end">
        <Button variant="primary" size="sm" disabled={!dirty} loading={save.isPending} onClick={() => save.mutate()}>
          保存下载源
        </Button>
      </div>
    </Card>
  )
}

export default function ComponentsPage() {
  const q = useQuery({
    queryKey: ['core'],
    queryFn: () => api<CoreData>('/api/core'),
    refetchInterval: (x) => (Object.values(x.state.data?.jobs ?? {}).some((j) => j.running) ? 700 : false),
  })
  const c = q.data
  return (
    <div className="mx-auto grid w-full max-w-4xl gap-4 p-4 md:p-6">
      <TopBar
        title="组件更新"
        desc={`下载${c?.running ? '经代理(透明代理运行中)' : '直连(透明代理未运行)'};下载后校验 SHA-256、检查内容并用当前配置验证,全部通过才替换,失败不影响运行。`}
      />
      <AppUpdateCard />
      {c && (
        <>
          <ComponentCard
            title="Xray 内核"
            desc="负责所有代理协议与分流的核心程序"
            component="xray"
            job={c.jobs.xray}
            canUpdate={c.xray.managed}
            status={<Badge tone={c.xray.version ? 'success' : 'danger'}>{c.xray.version ? `v${c.xray.version}` : '未找到'}</Badge>}
            info={
              <>
                <span className="break-all">{c.xray.path}</span>
                {!c.xray.managed && <span>不是由 StarGate 安装的 Xray,不能在线更新。</span>}
              </>
            }
          />
          <div className="grid gap-4 md:grid-cols-2">
            {c.geo.map((g) => (
              <GeoCard key={g.name} g={g} job={c.jobs[g.name]} />
            ))}
          </div>
          <div className="grid gap-4 md:grid-cols-2">
            <ScheduleCard name="geo" hint="检查 geoip / geosite 是否有新版本,有则下载、验证并替换" />
            <ScheduleCard name="xray" hint="检查 Xray 新版本,验证能加载当前配置后才切换" />
          </div>
          <SourceSettings core={c} />
          <p className="px-1 text-xs text-muted">
            StarGate 版本 {c.stargate_version} · 规则数据目录 {c.asset_dir}
          </p>
        </>
      )}
    </div>
  )
}
